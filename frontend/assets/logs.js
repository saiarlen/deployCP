document.addEventListener('DOMContentLoaded', () => {
  const controls = document.getElementById('log-controls');
  if (!controls) return;
  const log = id => document.getElementById('log-' + id);
  const status = log('summary-label'), count = log('summary-count'), warning = log('warning');
  if (!window.panel) {
    status.textContent = 'Reload this page to use the log viewer.';
    return;
  }

  const archive = controls.querySelector('[data-log-export]');
  const file = log('file'), limit = log('lines'), viewer = log('viewer'), search = log('search');
  const follow = log('autoscroll'), live = log('live'), jump = log('jump');
  let started = false, pending, interval;
  let content, buffered, lines = [], shown = [], paused = false;
  const markLimit = 5000;
  let timer = null, worker, total = 0, active = 0, queuedStep = 0;
  const pressed = id => log(id).getAttribute('aria-pressed') === 'true';
  const escape = text => text.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');

  // Tokenize plain text once, before escaping it for display.
  const tokens = /(\d{4}\/\d{2}\/\d{2}\s\d{2}:\d{2}:\d{2}|\d{2}\/\w+\/\d{4}:\d{2}:\d{2}:\d{2}\s[+\-]\d{4}|\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2})|\b(\d{1,3}(?:\.\d{1,3}){3})\b|\b(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)(?=\s)|(?:^|(?<=\s))([2-5]\d{2})(?=\s|$)|(?<!\S)(\/[^\s"<>]*)|\b(INFO|DEBUG|TRACE|ERROR|FATAL|WARN(?:ING)?)\b/gi;
  const levels = {info:'info-level',debug:'debug',trace:'debug',error:'err',fatal:'err',warn:'warn',warning:'warn'};
  function colorize(line) {
    let offset = 0, html = '';
    for (const match of line.matchAll(tokens)) {
      const kind = match[1] ? 'date' : match[2] ? 'ip' : match[3] ? 'method' :
        match[4] ? ['ok','redirect','warn','err'][Number(match[4][0])-2] :
        match[5] ? 'path' : levels[match[6].toLowerCase()];
      html += escape(line.slice(offset,match.index)) + '<span class="log-' + kind + '">' + escape(match[0]) + '</span>';
      offset = match.index + match[0].length;
    }
    return html + escape(line.slice(offset));
  }

  function stopSearch() {
    clearTimeout(timer);
    timer = null;
    worker?.terminate();
    worker = null;
    log('matches').hidden = log('download').disabled = log('copy').disabled = true;
    search.removeAttribute('aria-invalid');
    total = active = 0;
  }
  function empty(message) {
    shown = [];
    viewer.innerHTML = '<div class="log-empty">' + escape(message) + '</div>';
  }
  function highlight(line, ranges, first) {
    if (!ranges.length) return colorize(line);
    // Bound the number of DOM nodes even for an expression matching every character.
    const start = total > markLimit ? (active - first) * 2 : 0;
    if (start < 0 || start >= ranges.length) return escape(line);
    let html = '', offset = 0;
    for (let i = start; i < ranges.length; i += 2) {
      const at = ranges[i], end = at + ranges[i+1];
      html += escape(line.slice(offset,at)) + '<mark>' + escape(line.slice(at,end)) + '</mark>';
      offset = end;
      if (total > markLimit) break;
    }
    return html + escape(line.slice(offset));
  }
  function move(step) {
    if (!total) return;
    active = (active + total + step) % total;
    log('position').textContent = (active+1).toLocaleString() + ' / ' + total.toLocaleString();
    const previous = viewer.querySelector('.current');
    previous?.classList.remove('current');
    previous?.querySelector('mark.active')?.classList.remove('active');
    const n = shown.findIndex(row => active < row.first + row.ranges.length/2);
    const row = shown[n], node = viewer.children[n];
    if (total > markLimit) {
      if (previous && previous !== node) {
        const old = previous.lastElementChild;
        old.textContent = old.textContent;
      }
      node.lastElementChild.innerHTML = highlight(lines[row.index],row.ranges,row.first);
    }
    node.classList.add('current');
    const mark = node.querySelectorAll('mark')[total > markLimit ? 0 : active-row.first];
    mark.classList.add('active');
    const box = viewer.getBoundingClientRect(), hit = mark.getBoundingClientRect();
    if (hit.top < box.top || hit.bottom > box.bottom) viewer.scrollTop += hit.top - box.top - viewer.clientHeight/2;
    if (hit.left < box.left || hit.right > box.right) viewer.scrollLeft += hit.left - box.left - viewer.clientWidth/2;
  }
  function render(rows, end, error) {
    const step = queuedStep;
    queuedStep = 0;
    if (error || !rows.length) {
      paused = false;
      showJump();
    }
    if (error) {
      search.setAttribute('aria-invalid','true');
      count.textContent = '';
      empty(error);
      return;
    }
    shown = rows;
    count.textContent = (rows.length === lines.length ? '' : rows.length + ' of ') + lines.length + (lines.length === 1 ? ' line' : ' lines');
    if (!rows.length) return empty(lines.length ? 'No lines match your filter' : 'Log file is empty');
    for (const row of rows) {
      row.first = total;
      total += row.ranges.length/2;
    }
    if (total) active = step ? (step % total + total) % total : end ? total - 1 : 0;
    viewer.innerHTML = rows.map(({index,ranges,first}) =>
      '<div class="log-line"><span class="log-line-no" aria-hidden="true">' + (index+1) +
      '</span><div class="log-line-text">' + highlight(lines[index],ranges,first) + '</div></div>').join('');
    log('download').disabled = log('copy').disabled = false;
    log('matches').hidden = !total;
    if (total) viewer.scrollLeft = viewer.scrollTop = 0;
    if (end || (!total && follow.checked && !paused)) viewer.scrollTop = viewer.scrollHeight;
    move(0);
    trackScroll();
  }

  function filter(end = false) {
    stopSearch();
    if (content === undefined) return;
    const query = search.value;
    if (!query) return render(lines.map((_,index) => ({index,ranges:[]})),end);
    if (!pressed('regex')) {
      const literal = new RegExp(query.replace(/[.*+?^$(){}|[\]\\]/g,'\\$&'), 'gi');
      const rows = [];
      lines.forEach((line,index) => {
        const ranges = [];
        for (const hit of line.matchAll(literal)) ranges.push(hit.index,hit[0].length);
        if (ranges.length) rows.push({index,ranges});
      });
      return render(rows,end);
    }
    // Run user patterns off the main thread and discard superseded searches.
    const finish = (rows,error) => {
      stopSearch();
      render(rows,end,error);
    };
    const unavailable = () => finish([], 'Regex search unavailable. Turn off Regex to search for text.');
    try {
      const job = worker = new Worker(controls.dataset.worker);
      job.onmessage = e => {
        if (worker === job) finish(e.data, e.data ? '' : 'Invalid regular expression. Check your pattern.');
      };
      job.onerror = () => { if (worker === job) unavailable(); };
      timer = setTimeout(() => finish([], 'Search timed out. Simplify your expression.'), 1500);
      job.postMessage({query,lines});
    } catch { unavailable(); }
  }

  function showJump() {
    jump.hidden = !buffered && !paused;
    const label = buffered ? 'New lines · Jump to latest' : 'Jump to latest';
    const caption = jump.querySelector('span');
    if (caption.textContent !== label) caption.textContent = label;
  }
  function display(snapshot, end = false) {
    buffered = null;
    showJump();
    status.textContent = 'Updated ' + snapshot.time;
    if (snapshot.text === content) return;
    content = snapshot.text;
    lines = content ? content.replace(/\r?\n$/, '').split(/\r?\n/) : [];
    filter(end);
  }
  function latest() {
    paused = false;
    if (buffered) return display(buffered,true);
    if (total) move(total - active - 1);
    showJump();
    viewer.scrollTop = viewer.scrollHeight;
  }
  function trackScroll() {
    if (!viewer.clientHeight) return;
    paused = viewer.scrollHeight - viewer.scrollTop - viewer.clientHeight > 12;
    showJump();
  }
  viewer.addEventListener('scroll',trackScroll);
  jump.addEventListener('click', latest);

  function reset(label,message) {
    stopSearch();
    queuedStep = 0;
    content = buffered = undefined;
    lines = [];
    paused = false;
    showJump();
    warning.hidden = true;
    status.textContent = label;
    count.textContent = '';
    log('meta').textContent = file.value;
    empty(message);
  }
  function updateArchive() {
    const type = file.selectedOptions[0]?.dataset.type;
    const selected = file.value;
    archive.hidden = !selected || selected === 'runtime-info.json' ||
      !['access','error','runtime','stdout','stderr','journal','custom','panel','other','log'].includes(type);
    const source = archive.elements.file;
    if (source.value === selected) return;
    source.value = selected;
    archive.action = controls.dataset.base + '/log-content';
    archive.dispatchEvent(new Event('change'));
  }
  function failed(error, list) {
    if (error.status === 401 || error.status === 403 || error.details?.login) {
      file.replaceChildren(new Option('Unavailable',''));
      live.checked = false;
      live.dispatchEvent(new Event('change'));
      updateArchive();
      reset('Access denied',error.notice?.code==='SESSION_EXPIRED'?error.message:'Check your sign-in and permissions. Use Refresh to retry.');
    } else if (content !== undefined) {
      warning.textContent = 'Refresh failed. Showing the last successful result. Use Refresh to retry.' + (error.notice?' '+error.message:'');
      warning.hidden = false;
    } else if (list) {
      file.replaceChildren(new Option('Unavailable',''));
      updateArchive();
      reset('Log list unavailable','Unable to load the log list. Use Refresh to retry.');
    } else reset('Failed to load','Failed to load log file. Use Refresh to retry.');
  }
  function runtimeLog(){
    if(controls.closest('.manage-panel')?.dataset.destination!=='runtime-logs')return false;
    const source=Array.from(file.options).find(option=>['journal','stdout','stderr','runtime'].includes(option.dataset.type)&&option.value!=='runtime-info.json');
    if(!source){
      window.panel.tell({kind:'info',title:'No runtime log is available.',hint:'Choose another file from the log list.'});
      return false;
    }
    if(source.value===file.value)return false;
    file.value=source.value;
    return true;
  }
  function setFiles(files) {
    if (!Array.isArray(files)) throw Error('Invalid log list');
    const selected = file.value;
    const options = files.map(item => {
      if (!item || typeof item.name !== 'string' || !item.name) throw Error('Invalid log file');
      const type = item.type || 'log';
      const option = new Option(type[0].toUpperCase()+type.slice(1)+' · '+item.name,item.name,false,item.name === selected);
      option.dataset.type = type;
      return option;
    });
    file.replaceChildren(...options);
    if(!selected)runtimeLog();
    if (!options.length) {
      file.add(new Option('No log files',''));
      reset('No log files','No log files available.');
    }
  }

  // A refresh can include both the file list and its content. Only a change
  // of file or line count can supersede an unfinished read.
  async function load({list = false, auto = false} = {}) {
    if (pending && (list || auto || file.disabled)) return;
    pending?.controller.abort();
    const controller = new AbortController();
    pending = {controller,auto};
    const request = path => window.panel.request(controls.dataset.base + path,{
      signal:AbortSignal.any([controller.signal,AbortSignal.timeout(20000)])
    });
    log('update').disabled = true;
    try {
      if (list) {
        file.disabled = limit.disabled = true;
        const data = await request('/log-files');
        if (controller.signal.aborted) return;
        // A nil Go slice encodes as null. A missing field is a failed refresh.
        setFiles(data.files === null ? [] : data.files);
        file.disabled = limit.disabled = false;
        list = false;
      }
      updateArchive();
      if (!file.value) return;
      const source = file.value, lines = limit.value;
      if (log('meta').textContent !== source) reset('Fetching…','Loading logs…');
      const data = await request('/log-content?' + new URLSearchParams({file:source,lines}));
      if (controller.signal.aborted) return;
      if (typeof data.content !== 'string' || (data.file !== undefined && data.file !== source) ||
          (data.lines !== undefined && data.lines !== Number(lines))) throw Error('Invalid log response');
      const snapshot = {text:data.content,time:new Date().toLocaleTimeString(undefined,{timeZone:document.body.dataset.timezone})};
      warning.hidden = true;
      // Keep a single bounded snapshot while the reader is examining older lines.
      if (auto && content !== undefined && (paused || selectedRange())) {
        buffered = snapshot.text === content ? null : snapshot;
        showJump();
      } else display(snapshot,auto && follow.checked);
    } catch (error) {
      if (!controller.signal.aborted) failed(error,list);
    } finally {
      if (pending?.controller === controller) {
        pending = null;
        file.disabled = limit.disabled = log('update').disabled = false;
      }
    }
  }

  function selectedRange() {
    const selection = window.getSelection();
    if (!selection?.rangeCount || selection.isCollapsed) return;
    const range = selection.getRangeAt(0);
    // Dragging beyond the last row still selects part of the log. Clip the
    // range to the intersecting text cells instead of copying every line.
    if (range.intersectsNode(viewer)) return range;
  }
  function selectionText(range) {
    return Array.from(viewer.querySelectorAll('.log-line-text')).filter(node => range.intersectsNode(node)).map(node => {
      const part = document.createRange();
      part.selectNodeContents(node);
      if (node.contains(range.startContainer)) part.setStart(range.startContainer,range.startOffset);
      if (node.contains(range.endContainer)) part.setEnd(range.endContainer,range.endOffset);
      return part.toString();
    }).join('\n');
  }
  const shownText = () => shown.map(row => lines[row.index]).join('\n');
  log('copy').addEventListener('mousedown', e => e.preventDefault());
  log('copy').addEventListener('click', async () => {
    const range = selectedRange();
    const text = range ? selectionText(range) : shownText();
    if (!text) return window.panel.tell({kind:'info',title:'Select log text to copy.'});
    try {
      await navigator.clipboard.writeText(text);
      window.panel.tell({kind:'success',title:range ? 'Selection copied' : 'Displayed lines copied'});
    } catch {
      window.panel.tell({kind:'error',title:'Clipboard unavailable. Select the text and copy it manually.'});
    }
  });
  log('download').addEventListener('click', () => {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([shownText()],{type:'text/plain;charset=utf-8'}));
    link.download = file.value.split('/').pop().replace(/[^\w.-]/g,'_') + '.txt';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href),1000);
  });

  function save(key,value) {
    try { localStorage.setItem('deploycp.logs.'+key,String(value)); } catch {}
  }
  function wrap(enabled) {
    log('wrap').setAttribute('aria-pressed',String(enabled));
    viewer.classList.toggle('no-wrap',!enabled);
    if (!paused && follow.checked && !search.value) viewer.scrollTop = viewer.scrollHeight;
  }
  try {
    wrap(localStorage.getItem('deploycp.logs.wrap') !== 'false');
    follow.checked = localStorage.getItem('deploycp.logs.follow') !== 'false';
    follow.dispatchEvent(new Event('change'));
  } catch {}
  log('wrap').addEventListener('click', () => {
    wrap(!pressed('wrap'));
    save('wrap',pressed('wrap'));
  });
  follow.addEventListener('change', () => {
    save('follow',follow.checked);
    if (follow.checked) latest();
  });
  log('regex').addEventListener('click', () => {
    queuedStep = 0;
    log('regex').setAttribute('aria-pressed',String(!pressed('regex')));
    filter();
  });
  log('prev').addEventListener('click', () => move(-1));
  log('next').addEventListener('click', () => move(1));
  search.addEventListener('input', () => {
    queuedStep = 0;
    stopSearch();
    timer = setTimeout(() => {
      if (!search.value && follow.checked) paused = false;
      filter();
    },150);
  });
  search.addEventListener('keydown', e => {
    if (e.key !== 'Enter' || e.isComposing) return;
    e.preventDefault();
    const step = e.shiftKey ? -1 : 1;
    // Apply navigation to the next result if the debounce or worker is still pending.
    if (timer !== null && search.value) queuedStep += step;
    else move(step);
  });
  document.addEventListener('keydown', e => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'f' && search.getClientRects().length) {
      e.preventDefault();
      search.focus();
      search.select();
    }
  });
  for (const field of [file,limit]) field.addEventListener('change', () => {
    buffered = null;
    paused = false;
    showJump();
    load();
  });
  log('update').addEventListener('click',() => load({list:true}));
  function pollingAllowed() {
    return live.checked && !document.hidden && controls.getClientRects().length > 0;
  }
  function poll() {
    if (pollingAllowed()) load({list:!file.value,auto:true});
  }
  function cancelHiddenPoll() {
    if (pending?.auto && !pollingAllowed()) pending.controller.abort();
  }
  document.addEventListener('visibilitychange',cancelHiddenPoll);
  document.addEventListener('platform-section',cancelHiddenPoll);
  live.addEventListener('change', () => {
    clearInterval(interval);
    if (live.checked) {
      poll();
      interval = setInterval(poll,3000);
    } else cancelHiddenPoll();
  });
  // Platform titles and status badges can wrap onto additional lines.
  const layout = new ResizeObserver(() => {
    if (!viewer.clientHeight) return;
    if (!document.body.classList.contains('pm-fullscreen')) {
      const offset = Math.ceil(controls.getBoundingClientRect().top + window.scrollY) + 12;
      controls.style.setProperty('--log-offset',offset+'px');
    }
    if (follow.checked && !paused && !search.value) viewer.scrollTop = viewer.scrollHeight;
  });
  layout.observe(viewer);
  const heading = document.querySelector('.pm-heading');
  if (heading) layout.observe(heading);
  function openLogs() {
    if(started&&file.value&&!file.disabled&&runtimeLog())file.dispatchEvent(new Event('change'));
    if (!started && controls.getClientRects().length) {
      started = true;
      load({list:true});
    }
  }
  document.addEventListener('deploycp:logs',openLogs);
  openLogs();
});
