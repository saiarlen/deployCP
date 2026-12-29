document.addEventListener('DOMContentLoaded', () => {
  const one = selector => document.querySelector(selector);
  // ── Log Viewer ──
  var logControls = one('#log-controls');
  if (logControls) {
    const expand=one('#log-expand');
    expand.onclick=()=>{
      const expanded=logControls.classList.toggle('pm-expanded');
      expand.setAttribute('aria-pressed',String(expanded));
      expand.textContent=expanded?'Exit expanded view':'Expand';
      if(expanded)logControls.scrollIntoView({block:'start'});
    };
    var logBase = logControls.dataset.base;
    var pending, listing, started = false;
    function pageEscape(value) {
      return value.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
    }
    var allLogFiles = [];
    var rawLogLines = [];
    var logLiveInterval = null;

    function loadLogFiles() {
      if (listing) return;
      if (pending) { pending.abort(); pending=null; }
      var selected = one('#log-file').value;
      document.querySelectorAll('#log-update, #log-file, #log-lines').forEach(el => el.disabled = true);
      listing = window.panel.request(logBase + '/log-files').then(function (data) {
        allLogFiles = data.files || [];
        renderLogFileOptions();
        if (allLogFiles.some(function(item) { return item.name === selected; })) one('#log-file').value = selected;
        if (allLogFiles.length) loadLogContent();
        else {
          rawLogLines = [];
          document.querySelectorAll('#log-meta, #log-summary-count').forEach(el => el.textContent = '');
          one('#log-summary-label').textContent = 'No log files';
          one('#log-viewer').innerHTML = '<div class="log-empty">No site logs available.</div>';
        }
      }).catch(function(){
        allLogFiles = [];
        rawLogLines = [];
        document.querySelectorAll('#log-meta, #log-summary-count').forEach(el => el.textContent = '');
        one('#log-file').replaceChildren(new Option('Unavailable',''));
        one('#log-summary-label').textContent = 'Log list unavailable';
        one('#log-viewer').innerHTML = '<div class="log-empty">Unable to load the log list. Use Refresh to retry.</div>';
      }).finally(function(){
        listing = null;
        document.querySelectorAll('#log-file, #log-lines').forEach(el => el.disabled = false);
        if (!pending) one('#log-update').disabled = false;
      });
    }

    function renderLogFileOptions() {
      const select = one('#log-file'); select.replaceChildren();
      if (!allLogFiles.length) {
        select.add(new Option('No log files',''));
        return;
      }
      for (var i = 0; i < allLogFiles.length; i++) {
        var item = allLogFiles[i];
        var label = (item.type ? item.type.charAt(0).toUpperCase() + item.type.slice(1) : 'Log') + ' · ' + item.name;
        select.add(new Option(label, item.name));
      }
    }

    function renderLogContent() {
      var query = one('#log-search').value.trim();
      var lines = rawLogLines.slice();
      var re = null;
      if (query) {
        try { re = new RegExp(query, 'i'); } catch(e) { re = null; }
        lines = lines.filter(function(line) {
          if (re) return re.test(line);
          return line.toLowerCase().indexOf(query.toLowerCase()) !== -1;
        });
      }
      var count = rawLogLines.length;
      var prefix = lines.length === count ? '' : lines.length + ' of ';
      one('#log-summary-count').textContent = prefix + count + (count === 1 ? ' line' : ' lines');
      if (!lines.length) {
        one('#log-viewer').innerHTML = '<div class="log-empty">' + (rawLogLines.length ? 'No lines match your filter' : 'Log file is empty') + '</div>';
        return;
      }
      var html = '';
      for (var i = 0; i < lines.length; i++) {
        var line = lines[i];
        var match = re && re.exec(line);
        var index = match ? match.index : line.toLowerCase().indexOf(query.toLowerCase());
        var length = match ? match[0].length : query.length;
        var highlighted = index >= 0 && length > 0;
        var colored = highlighted ? pageEscape(line.slice(0,index)) + '<mark>' +
          pageEscape(line.slice(index,index+length)) + '</mark>' + pageEscape(line.slice(index+length)) : colorizeLog(line);
        html += '<div class="log-line' + (highlighted ? ' log-line-highlight' : '') + '"><span class="log-line-no">' + (i + 1) + '</span><div class="log-line-text">' + colored + '</div></div>';
      }
      one('#log-viewer').innerHTML = html;
      if (one('#log-autoscroll').checked) {
        var viewer = document.getElementById('log-viewer');
        viewer.scrollTop = viewer.scrollHeight;
      }
    }

    function loadLogContent() {
      var file = one('#log-file').value;
      if (!file) {
        rawLogLines = [];
        one('#log-meta').textContent = 'No file loaded';
        one('#log-summary-label').textContent = 'Select a log file';
        one('#log-summary-count').textContent = '';
        one('#log-viewer').innerHTML = '<div class="log-empty">Select a log file and press Refresh to load the latest lines.</div>';
        return;
      }
      var lines = one('#log-lines').value;
      if (pending) { pending.abort(); pending=null; }
      if (one('#log-meta').textContent !== file) {
        rawLogLines = [];
        one('#log-summary-count').textContent = '';
        one('#log-viewer').replaceChildren();
      }
      one('#log-update').disabled = true;
      one('#log-meta').textContent = file;
      one('#log-summary-label').textContent = 'Fetching...';
      const controller = pending = new AbortController();
      window.panel.request(logBase + '/log-content?' + new URLSearchParams({file,lines}), {
        signal: AbortSignal.any([controller.signal,AbortSignal.timeout(20000)])
      }).then(function (data) {
        if (pending !== controller) return;
        var content = (data.content || '').replace(/\r?\n$/, '');
        if (!content) {
          rawLogLines = [];
          one('#log-summary-label').textContent = 'Empty file';
          one('#log-summary-count').textContent = '0 lines';
          one('#log-viewer').innerHTML = '<div class="log-empty">Log file is empty</div>';
          return;
        }
        rawLogLines = content.split('\n');
        one('#log-summary-label').textContent = 'Updated ' + new Date().toLocaleTimeString();
        renderLogContent();
      }).catch(function () {
        if (pending !== controller) return;
        rawLogLines = [];
        one('#log-summary-label').textContent = 'Failed to load';
        one('#log-summary-count').textContent = '';
        one('#log-viewer').innerHTML = '<div class="log-empty">Failed to load log file</div>';
      }).finally(function () {
        if (pending !== controller) return;
        pending = null;
        one('#log-update').disabled = false;
      });
    }

    // Match plain text once. Never apply a second pattern to generated markup
    // or scan escaped URL entities as overlapping alternatives.
    var logTokens = /(\d{4}\/\d{2}\/\d{2}\s\d{2}:\d{2}:\d{2}|\d{2}\/\w+\/\d{4}:\d{2}:\d{2}:\d{2}\s[+\-]\d{4}|\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2})|\b(\d{1,3}(?:\.\d{1,3}){3})\b|\b(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)(?=\s)|(?:^|(?<=\s))([2-5]\d{2})(?=\s|$)|(\/[^\s"<>]*)/g;
    function colorizeLog(line) {
      var offset = 0, html = '', match;
      while ((match = logTokens.exec(line))) {
        var kind = match[1] ? 'date' : match[2] ? 'ip' : match[3] ? 'method' :
          match[4] ? ['ok','redirect','warn','err'][Number(match[4][0])-2] : 'path';
        html += pageEscape(line.slice(offset,match.index)) + '<span class="log-' + kind + '">' + pageEscape(match[0]) + '</span>';
        offset = logTokens.lastIndex;
      }
      return html + pageEscape(line.slice(offset));
    }

    // Event bindings
    document.querySelectorAll('#log-file, #log-lines').forEach(el => el.addEventListener('change', loadLogContent));
    one('#log-update').addEventListener('click', loadLogFiles);
    var logSearchTimer = null;
    one('#log-search').addEventListener('input', function() {
      clearTimeout(logSearchTimer);
      logSearchTimer = setTimeout(renderLogContent, 180);
    });

    // Live tail toggle
    one('#log-live').addEventListener('change', function() {
      if (this.checked) {
        if (!listing && !pending && allLogFiles.length) loadLogContent();
        logLiveInterval = setInterval(function() {
          if (!pending && !listing && !document.hidden && logControls.getClientRects().length) {
            if (allLogFiles.length) loadLogContent(); else loadLogFiles();
          }
        }, 3000);
      } else {
        if (logLiveInterval) { clearInterval(logLiveInterval); logLiveInterval = null; }
      }
    });

    // Keyboard shortcut: Ctrl+F focuses search
    document.addEventListener('keydown', function(e) {
      if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
        var search = one('#log-search');
        if (search.getClientRects().length && one('[data-panel="logs"]').classList.contains('manage-panel-active')) {
          e.preventDefault();
          search.focus(); search.select();
        }
      }
    });

    function openLogs() {
      if (!started && logControls.getClientRects().length) { started = true; loadLogFiles(); }
    }
    document.addEventListener('deploycp:logs', openLogs);
    openLogs();
  }
});
