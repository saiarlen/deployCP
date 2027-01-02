document.addEventListener('DOMContentLoaded', () => {
  const one = selector => document.querySelector(selector);
  function div(className) {
    const el = document.createElement('div');
    el.className = className;
    return el;
  }
  function copyNotify(ok,msg){window.panel.tell({kind:ok?'success':'error',title:String(msg)});}
  var fm = one('#fm');
  if (fm && !window.panel) {
    one('#fm-statusbar').textContent = 'Reload this page to use the file manager.';
    return;
  }
  if (fm) {
    var fmUrl = fm.dataset.url;
    var fmCsrf = fm.dataset.csrf;
    var fmRootPath = fm.dataset.rootPath || '/';
    var fmCwd = '';
    var fmCwdParent = '';
    var fmCwdPath = '/';
    var fmRootHash = '';
    var fmSelectedMap = Object.create(null);
    var fmSelectedOrder = [];
    var fmVisibleFiles = [];
    var fmLastSelectedHash = '';
    var fmClipboard = null;
    var fmUploadQueue = [];
    var fmUploadBusy = false;
    var fmMonaco = null;
    const documents = new Map();
    let activeDoc = null, editing = false, openingEditor = null, closing = false;
    let showHidden = true, fileFilter = 'all';
    const history = [];
    let historyIndex = -1;
    const settings = {fontSize:13, wordWrap:'on', minimap:window.innerWidth>900};
    const editorTheme = () => document.body.classList.contains('light-theme') ? 'vs' : 'vs-dark';
    window.addEventListener('dc-theme', () => {
      if (fmMonaco) monaco.editor.setTheme(editorTheme());
    });

    require.config({ paths: { vs: new URL('/assets/vendor/vs', location.origin).href } });
    var extLangs = {
      js:'javascript',jsx:'javascript',mjs:'javascript',ts:'typescript',tsx:'typescript',json:'json',
      html:'html',htm:'html',css:'css',scss:'scss',less:'less',php:'php',py:'python',go:'go',
      rb:'ruby',rs:'rust',java:'java',c:'c',h:'c',cpp:'cpp',cs:'csharp',
      sh:'shell',bash:'shell',zsh:'shell',sql:'sql',yml:'yaml',yaml:'yaml',
      md:'markdown',xml:'xml',svg:'xml',toml:'ini',ini:'ini',cfg:'ini',conf:'ini',env:'ini',
      txt:'plaintext',log:'plaintext'
    };

    function getLang(name) {
      if (!name) return 'plaintext';
      var n = name.toLowerCase();
      if (n === 'dockerfile') return 'dockerfile';
      if (n === 'makefile') return 'makefile';
      const ext=n.split('.').pop();
      return Object.hasOwn(extLangs,ext)?extLangs[ext]:'plaintext';
    }

    function fmToast(ok, msg, notice) {
      if(!ok && byID('modal').getClientRects().length){
        let issue=one('#fm-modal-form .notice-message');
        if(!issue){
          issue=document.createElement('p');
          issue.setAttribute('role','alert');
          issue.className='notice-message pw-error';
          one('#fm-modal-body').append(issue);
        }
        issue.textContent=notice?[notice.title,notice.hint,notice.reference&&'Reference '+notice.reference].filter(Boolean).join(' '):msg;
        return;
      }
      if(notice)return window.panel.tell(notice);
      copyNotify(ok, msg);
    }

    function fmEscape(text) {
      const span = document.createElement('span');
      span.textContent = text == null ? '' : String(text);
      return span.innerHTML.replace(/"/g, '&quot;').replace(/'/g, '&#39;');
    }

    function fmSetButtonLoading(btn, loading, busyText) {
      if (!btn) return;
      if (loading) {
        if (!btn.dataset.fmHtml) btn.dataset.fmHtml = btn.innerHTML;
        btn.classList.add('is-loading');
        btn.disabled = true;
        if (busyText) btn.innerHTML = '<i data-lucide="loader-circle"></i> ' + fmEscape(busyText);
      } else {
        btn.classList.remove('is-loading');
        btn.disabled = false;
        if (btn.dataset.fmHtml) {
          btn.innerHTML = btn.dataset.fmHtml;
          delete btn.dataset.fmHtml;
        }
      }
      if (typeof lucide !== 'undefined') lucide.createIcons();
    }

    function fmSetBusy(message) {
      one('#fm-statusbar').textContent = message || 'Working...';
    }

    let inflight = 0;
    function fmApi(params, cb, onErr, options) {
      const mutation = !['open','tree','get'].includes(params.cmd);
      if (mutation) {
        if (!canAct()) return fmToast(false,'Wait for the current operation to finish.');
        writing = true;
        fmUpdateStatusbar();
      }
      params._csrf = fmCsrf;
      if (options && options.button) fmSetButtonLoading(options.button, true, options.buttonText);
      if (options && options.busyText) fmSetBusy(options.busyText);
      const body = new URLSearchParams();
      for (const [name, value] of Object.entries(params)) {
        for (const item of [].concat(value)) body.append(name, item ?? '');
      }
      inflight++;
      fm.setAttribute('aria-busy', 'true');
      window.panel.request(fmUrl, {method:'POST', body}).then(function(data) {
        if (mutation) writing = false;
        var result = { rm: 'removed', chmod: 'changed', mkdir: 'added', mkfile: 'added', rename: 'added', paste: 'added', archive: 'added', extract: 'added' }[params.cmd];
        var error = data && data.error;
        const expected = ['rm','paste'].includes(params.cmd)?params['targets[]'].length:1;
        const removed=params.cmd==='rm' || (params.cmd==='paste' && params.cut==='1') ? params['targets[]'] : null;
        if (!error && result && (!Array.isArray(data?.[result]) || data[result].length!==expected ||
            (removed && (!Array.isArray(data.removed) || data.removed.length!==expected || removed.some((hash,i)=>hash!==data.removed[i]))) ||
            (params.cmd==='chmod' && data.changed[0]?.hash!==params.target))) {
          error = 'Could not verify the operation. Refresh the folder.';
        }
        if (error) {
          if (!options?.silentError) fmToast(false,error,data?.notice);
          if (onErr) onErr(error, data);
          return;
        }
        if (cb) cb(data || {});
      }).catch(function(xhr) {
        if (mutation) writing = false;
        const msg = xhr.notice ? xhr.message : 'File manager request failed. Refresh the folder to check its state.';
        if (!options?.silentError) fmToast(false,msg,xhr.notice);
        if (onErr) onErr(msg, xhr);
      }).finally(function() {
        if (!--inflight) fm.removeAttribute('aria-busy');
        if (options && options.button) fmSetButtonLoading(options.button, false);
        fmUpdateStatusbar();
      });
    }

    function fmFormatSize(bytes) {
      if (!Number.isFinite(bytes) || bytes < 0) return '—';
      var u = ['B','KiB','MiB','GiB'];
      var i = 0;
      while (bytes >= 1024 && i < u.length - 1) { bytes /= 1024; i++; }
      return (i === 0 ? bytes : bytes.toFixed(1)) + ' ' + u[i];
    }

    function fmFormatDate(ts) {
      if (!ts) return '';
      var d = new Date(ts * 1000);
      return d.toLocaleDateString(undefined,{timeZone:document.body.dataset.timezone}) + ' ' + d.toLocaleTimeString([], {timeZone:document.body.dataset.timezone,hour:'2-digit',minute:'2-digit'});
    }

    function fmIsText(name, mime) {
      var lowerName = (name || '').toLowerCase();
      if (lowerName === '.env' || lowerName === '.gitignore' || lowerName === '.htaccess' || lowerName === '.npmrc' || lowerName === '.editorconfig') return true;
      if (lowerName === 'dockerfile' || lowerName === 'makefile') return true;
      if (mime && (mime.indexOf('text/') === 0 || mime === 'application/json' || mime === 'application/javascript' || mime === 'application/xml' || mime === 'application/x-httpd-php' || mime === 'application/x-sh')) return true;
      var ext = lowerName.indexOf('.') >= 0 ? lowerName.split('.').pop() : '';
      return Object.hasOwn(extLangs,ext);
    }

    function fmIsArchive(file) {
      if (!file || file.mime === 'directory') return false;
      var lowerName = (file.name || '').toLowerCase();
      return lowerName.endsWith('.zip') || lowerName.endsWith('.tar.gz') || lowerName.endsWith('.tgz') || lowerName.endsWith('.tar');
    }

    function fmSetSelectedFiles(files) {
      fmSelectedMap = Object.create(null);
      fmSelectedOrder = [];
      (files || []).forEach(function(file) {
        if (!file || !file.hash || file.volumeid) return;
        if (fmSelectedMap[file.hash]) return;
        fmSelectedMap[file.hash] = file;
        fmSelectedOrder.push(file.hash);
      });
      fmLastSelectedHash = fmSelectedOrder.at(-1) || '';
      fmSyncSelectionUI();
    }

    function fmSelectedFiles() {
      return fmSelectedOrder.map(function(hash) { return fmSelectedMap[hash]; }).filter(Boolean);
    }

    function fmSelectOnly(file) {
      fmSetSelectedFiles(file ? [file] : []);
    }

    function fmToggleSelection(file) {
      if (!file || !file.hash) return;
      if (fmSelectedMap[file.hash]) {
        delete fmSelectedMap[file.hash];
        fmSelectedOrder = fmSelectedOrder.filter(function(hash) { return hash !== file.hash; });
      } else {
        fmSelectedMap[file.hash] = file;
        fmSelectedOrder.push(file.hash);
      }
      fmLastSelectedHash = file.hash;
      fmSyncSelectionUI();
    }

    function fmSelectRange(file) {
      if (!file || !file.hash || !fmLastSelectedHash) {
        fmSelectOnly(file);
        return;
      }
      var start = fmVisibleFiles.findIndex(function(item) { return item.hash === fmLastSelectedHash; });
      var end = fmVisibleFiles.findIndex(function(item) { return item.hash === file.hash; });
      if (start < 0 || end < 0) {
        fmSelectOnly(file);
        return;
      }
      if (start > end) {
        var tmp = start;
        start = end;
        end = tmp;
      }
      const anchor = fmLastSelectedHash;
      fmSetSelectedFiles(fmVisibleFiles.slice(start, end + 1));
      fmLastSelectedHash = anchor;
    }

    function fmSelectAllVisible() {
      fmSetSelectedFiles(fmVisibleFiles);
    }

    function fmClearSelection() {
      fmSetSelectedFiles([]);
    }

    const byID = name => document.getElementById('fm-'+name);
    const rows = byID('rows'), tree = byID('sidebar'), branches = byID('branches'), warning = byID('warning');
    const search = document.createElement('input');
    search.id = 'fm-search';
    search.type = 'search';
    search.placeholder = 'Search this folder';
    search.autocomplete = 'off';
    search.spellcheck = false;
    search.setAttribute('aria-label',search.placeholder);
    fm.querySelector('.fm-search').append(search);
    const selectAll = document.createElement('input');
    selectAll.type = 'checkbox';
    selectAll.id = 'fm-btn-select-all';
    selectAll.setAttribute('aria-label','Select all visible items');
    byID('check-all').append(selectAll);
    const sortLabels = {name:'Name',size:'Size',ts:'Modified'};
    let sortBy = 'name', direction = 1, folderFiles = [];
    let opening = false, writing = false, retryFolder;
    const folderPath = () => (fmRootPath.replace(/\/$/, '') + (fmCwdPath === '/' ? '' : fmCwdPath)) || '/';
    const canAct = () => fmCwd && warning.hidden && !opening && !writing && !fmUploadBusy && !openingEditor && !closing;
    const icon = name => '<i data-lucide="'+name+'"></i>';

    function fmSyncSelectionUI() {
      for (const row of rows.children) {
        if (!row.file) continue;
        const selected = !!fmSelectedMap[row.file.hash];
        row.classList.toggle('is-selected',selected);
        row.querySelector('input[type=checkbox]').checked = selected;
      }
      const count = fmSelectedOrder.length;
      selectAll.disabled = !fmVisibleFiles.length;
      selectAll.checked = !!count && count === fmVisibleFiles.length;
      selectAll.indeterminate = !!count && !selectAll.checked;
      byID('bulk').hidden = !count;
      byID('selection-count').textContent = count+' selected';
      fmUpdateStatusbar();
    }

    function fmTargetsPayload(files) {
      return (files || []).map(function(file) { return file && file.hash; }).filter(Boolean);
    }

    function fmUpdateStatusbar() {
      const disabled = !canAct();
      byID('btn-back').disabled = !fmCwdParent || writing || !!openingEditor;
      byID('btn-refresh').disabled = opening || writing || !!openingEditor;
      byID('copy-path').disabled = !fmCwd;
      const navigating = opening || writing || fmUploadBusy || !!openingEditor || closing;
      byID('history-back').disabled = navigating || historyIndex<=0;
      byID('history-forward').disabled = navigating || historyIndex>=history.length-1;
      byID('edit-path').disabled = navigating || !fmRootHash;
      byID('hidden').disabled = navigating;
      byID('code').disabled = navigating || (!fmCwd && !documents.size);
      byID('browse').disabled = !!openingEditor || writing || closing;
      byID('editor-save').disabled = disabled || !activeDoc;
      byID('editor-close').disabled = navigating;
      for(const btn of byID('tabs').querySelectorAll('button'))btn.disabled=navigating;
      for (const button of fm.querySelectorAll('#fm-new,#fm-btn-upload,#fm-paste,[data-bulk],.fm-actions-menu,[data-quick]')) button.disabled = disabled;
      byID('clipboard').hidden = !fmClipboard;
      if (fmClipboard) {
        const label = byID('clipboard').querySelector('span');
        label.title = label.textContent = (fmClipboard.cut?'Cut ':'Copied ')+fmClipboard.name+' → '+(fmCwdPath==='/'?'Root':fmCwdPath);
      }
      if (writing || fmUploadBusy) return;
      const count = fmVisibleFiles.length;
      const folders = fmVisibleFiles.filter(f=>f.mime==='directory').length;
      const bytes = fmVisibleFiles.reduce((n,f)=>n+(f.mime==='directory'?0:Number(f.size)||0),0);
      const filtered = !!search.value || fileFilter!=='all' || !showHidden;
      const total = filtered ? count+' of '+folderFiles.length : count;
      const summary = opening ? 'Opening folder…' : !fmCwd ? 'Folder unavailable' :
        total+' item'+((filtered?folderFiles.length:count)===1?'':'s')+' · '+folders+' folder'+(folders===1?'':'s')+
        ' · '+(count-folders)+' file'+(count-folders===1?'':'s')+' · '+fmFormatSize(bytes);
      if (byID('statusbar').textContent !== summary) byID('statusbar').textContent = summary;
    }

    function fmDestinationHash(file) {
      if (file && file.mime === 'directory') return file.hash;
      return fmCwd;
    }

    for(const button of fm.querySelectorAll('.fm-toolbar button[title]')){
      button.setAttribute('aria-label',button.title);
    }
    function fmShowOverlay(selector) {
      one(selector).style.display='flex';
      document.dispatchEvent(new CustomEvent('platform-dialog',{detail:one(selector)}));
      if (typeof lucide !== 'undefined') lucide.createIcons();
    }

    function fmHideOverlay(selector) {
      one(selector).style.display='none';
      document.dispatchEvent(new CustomEvent('platform-dialog-close',{detail:one(selector)}));
    }

    function fmShowModal(options) {
      var modal = one('#fm-modal');
      one('#fm-modal-title').textContent = options.title || '';
      one('#fm-modal-subtitle').textContent = options.subtitle || '';
      one('#fm-modal-subtitle').hidden = !options.subtitle;
      one('#fm-modal-body').innerHTML = options.body || '';
      one('#fm-modal-confirm').textContent = options.confirmText || 'Save';
      one('#fm-modal-cancel').hidden = options.cancelText===false;
      one('#fm-modal-cancel').textContent = options.cancelText || 'Cancel';
      modal.onSubmit = options.onSubmit || null;
      fmShowOverlay('#fm-modal');
      setTimeout(function() {
        const input = one('#fm-modal').querySelector('input:not([type="hidden"]), textarea, select');
        input?.focus();
        input?.select?.();
      }, 20);
    }

    function fmHideModal() {
      if (writing) return;
      fmHideOverlay('#fm-modal');
      one('#fm-modal').onSubmit = null;
      one('#fm-modal-body').replaceChildren();
    }

    document.querySelectorAll('#fm-modal-close, #fm-modal-cancel').forEach(el => el.addEventListener('click', fmHideModal));
    one('#fm-modal-form').addEventListener('submit', function(e) {
      e.preventDefault();
      if (one('#fm-modal-confirm').disabled) return;
      var submit = one('#fm-modal').onSubmit;
      if (submit) submit(this);
    });

    function fmShowCreateModal(kind) {
      var isFolder = kind === 'folder';
      fmShowModal({
        title: isFolder ? 'Create New Folder' : 'Create New File',
        subtitle: isFolder ? 'Add a folder inside the current directory.' : 'Add a file inside the current directory.',
        confirmText: isFolder ? 'Create Folder' : 'Create File',
        body:
          '<div class="fm-modal-field">' +
            '<label for="fm-create-name">' + (isFolder ? 'Folder name' : 'File name') + '</label>' +
            '<input class="field" id="fm-create-name" name="name" placeholder="' + (isFolder ? 'e.g. assets' : 'e.g. index.html') + '" required>' +
          '</div>',
        onSubmit: function(form) {
          var name = form.elements.namedItem("name").value.trim();
          if (!name) return;
          fmApi({ cmd: isFolder ? 'mkdir' : 'mkfile', target: fmCwd, name: name }, function() {
            fmHideModal();
            fmOpen(fmCwd);
            fmToast(true, isFolder ? 'Folder created' : 'File created');
          }, null, { button: one('#fm-modal-confirm'), buttonText: isFolder ? 'Creating...' : 'Saving...', busyText: isFolder ? 'Creating folder...' : 'Creating file...' });
        }
      });
    }

    function fmShowPermissionsModal(file) {
      fmShowModal({
        title: 'Change Permissions',
        subtitle: 'Apply a Unix mode such as 0644 or 0755.',
        confirmText: 'Apply Permissions',
        body:
          '<div class="fm-permissions"><span></span><span>Read</span><span>Write</span><span>Execute</span>'+
          ['Owner','Group','Others'].map(who=>'<span>'+who+'</span>'+['read','write','execute'].map(bit=>
            '<input type="checkbox" aria-label="'+who+' '+bit+'">').join('')).join('')+'</div>'+
          '<div class="fm-modal-field">' +
            '<label for="fm-perm-mode">Permission mode</label>' +
            '<input class="field" id="fm-perm-mode" name="mode" pattern="0?[0-7]{3}" title="Use 000 to 777, optionally prefixed with 0" value="' + fmEscape(file.perms || '0755') + '" placeholder="0755" required>' +
            '<p class="fm-modal-help">Current item: <span class="font-mono">' + fmEscape(file.name) + '</span></p>' +
          '</div>',
        onSubmit: function(form) {
          var mode = form.elements.namedItem("mode").value.trim();
          if (!mode) return;
          fmApi({ cmd: 'chmod', target: file.hash, mode: mode }, function() {
            fmHideModal();
            fmOpen(fmCwd);
            fmToast(true, 'Permissions updated');
          }, null, { button: one('#fm-modal-confirm'), buttonText: 'Applying...', busyText: 'Updating permissions...' });
        }
      });
      const mode=byID('perm-mode'), bits=[...byID('modal-body').querySelectorAll('.fm-permissions input')];
      mode.oninput=()=>bits.forEach((box,i)=>{
        box.disabled=box.indeterminate=!mode.validity.valid;
        box.checked=mode.validity.valid && !!(parseInt(mode.value,8)&(256>>i));
      });
      for(const box of bits)box.onchange=()=>{
        mode.value='0'+bits.reduce((value,b)=>value*2+Number(b.checked),0).toString(8).padStart(3,'0');
        mode.oninput();
      };
      mode.oninput();
    }

    function fmShowCompressModal(files) {
      files = Array.isArray(files) ? files.filter(Boolean) : (files ? [files] : []);
      if (!files.length) return;
      var file = files[0];
      var baseName = files.length > 1 ? 'archive' : (file.name || 'archive').replace(/\.(tar\.gz|tgz|zip|tar)$/i, '');
      var defaultName = baseName + '.zip';
      fmShowModal({
        title: files.length > 1 ? 'Compress Selection' : 'Compress Item',
        subtitle: 'Create a .zip archive in the current directory.',
        confirmText: 'Compress',
        body:
          '<div class="fm-modal-field">' +
            '<label for="fm-archive-name">Archive name</label>' +
            '<input class="field" id="fm-archive-name" name="name" value="' + fmEscape(defaultName) + '" required>' +
          '</div>',
        onSubmit: function(form) {
          var name = form.elements.namedItem("name").value.trim();
          if (!name) return;
          fmApi({ cmd: 'archive', target: file.hash, 'targets[]': fmTargetsPayload(files), name: name }, function() {
            fmHideModal();
            fmOpen(fmCwd);
            fmToast(true, 'Archive created');
          }, null, { button: one('#fm-modal-confirm'), buttonText: 'Compressing...', busyText: 'Compressing selection...' });
        }
      });
    }

    function fmExtractArchive(file) {
      fmApi({ cmd: 'extract', target: file.hash, 'targets[]': file.hash }, function() {
        fmOpen(fmCwd);
        fmToast(true, 'Archive extracted');
      }, null, { busyText: 'Extracting archive...' });
    }

    // Hashes address paths. Moving a folder would also invalidate its open descendants.
    const itemPath = file => folderPath().replace(/\/$/,'')+'/'+file.name;
    function needsClose(paths){
      for(const doc of documents.values()){
        if(paths.some(path=>doc.path===path || doc.path.startsWith(path+'/'))){
          fmToast(false,'Close '+doc.path+' in Code Editor first.');
          return true;
        }
      }
      return false;
    }

    async function fmConfirmDelete(files) {
      if (!files.length || !canAct() || needsClose(files.map(itemPath))) return;
      const source = fmCwd;
      const label = files.length === 1 ? '“'+files[0].name+'”' : files.length+' selected items';
      const message = 'Permanently delete '+label+'? This cannot be undone.';
      const accepted = window.panel.ask ? await window.panel.ask(message,{title:'Delete '+(files.length>1?'selected items':'item')+'?',cta:'Delete'}) : window.confirm(message);
      if (!accepted || fmCwd !== source || !canAct()) return;
      fmApi({cmd:'rm','targets[]':fmTargetsPayload(files)},()=>{
        fmOpen(source);
        fmToast(true,files.length>1?'Items deleted':'Item deleted');
      },()=>fmOpen(source),{busyText:'Deleting…'});
    }

    function fmSetClipboard(files, cut) {
      files = Array.isArray(files) ? files.filter(Boolean) : (files ? [files] : []);
      if (!files.length) return;
      const paths=files.map(itemPath);
      if(cut && needsClose(paths)){
        fmClipboard=null;
        fmUpdateStatusbar();
        return;
      }
      fmClipboard = {
        paths, targets: fmTargetsPayload(files),
        source: fmCwdPath,
        cut: !!cut,
        name: files.length === 1 ? (files[0].name || 'item') : files.length + ' items'
      };
      fmClearSelection();
      fmToast(true, (cut ? 'Cut ' : 'Copied ') + fmClipboard.name);
    }

    function fmPaste(dstHash) {
      if (!canAct() || !fmClipboard || !fmClipboard.targets || !fmClipboard.targets.length) return;
      const wasCut = fmClipboard.cut;
      if(wasCut && (!dstHash || dstHash===fmCwd) && fmClipboard.source===fmCwdPath){
        return fmToast(false,'Choose a different destination folder to move these items.');
      }
      if(wasCut && needsClose(fmClipboard.paths))return;
      var payload = { cmd: 'paste', dst: dstHash || fmCwd, cut: fmClipboard.cut ? '1' : '0' };
      payload['targets[]'] = fmClipboard.targets;
      fmApi(payload, function() {
        if (wasCut) fmClipboard = null;
        fmOpen(dstHash || fmCwd);
        fmToast(true, wasCut ? 'Moved item' : 'Pasted item');
        fmUpdateStatusbar();
      }, function() {
        // A move may have completed only part of a batch.
        if (wasCut) fmClipboard = null;
        fmOpen(fmCwd);
      }, { busyText: 'Pasting selection...' });
    }

    function fmOpenUploadModal() {
      if (one('#fm-btn-upload').disabled) {
        fmToast(false, 'Wait for the folder to load before uploading.');
        return;
      }
      byID('upload-destination').textContent = 'To '+folderPath()+' · Confirm before replacing files. Closing clears the queue.';
      fmShowOverlay('#fm-upload-modal');
      fmRenderUploadQueue();
    }

    function fmHideUploadModal() {
      if (fmUploadBusy) return;
      fm.classList.remove('fm-dragging');
      fmHideOverlay('#fm-upload-modal');
      if (fmUploadQueue.some(function(item) { return item.status === 'Done'; })) fmOpen(fmCwd);
      fmUpdateStatusbar();
      fmUploadQueue = [];
      one('#fm-upload-list').replaceChildren();
    }

    function fmQueueFiles(files) {
      if (fmUploadBusy || !one('#fm-upload-modal').getClientRects().length) return;
      Array.prototype.forEach.call(files || [], function(file) {
        if (!file || needsClose([itemPath(file)])) return;
        if (file.size > 128 * 1024 * 1024) { fmToast(false, 'Maximum file size is 128 MiB'); return; }
        fmUploadQueue.push({ file: file, target: fmCwd, path: fmCwdPath, progress: 0, status: 'Queued' });
      });
      fmRenderUploadQueue();
    }

    function fmRenderUploadQueue() {
      const list = one('#fm-upload-list');
      for (const id of ['upload-cancel','upload-close','upload-dropzone']) byID(id).disabled = fmUploadBusy;
      const retry = fmUploadQueue.some(item=>item.failed);
      const done = fmUploadQueue.filter(item=>item.done).length;
      byID('upload-summary').textContent = fmUploadQueue.length ? done+' of '+fmUploadQueue.length+' processed · '+fmFormatSize(fmUploadQueue.reduce((n,i)=>n+i.file.size,0)) : '';
      if (!fmUploadBusy) {
        byID('upload-start').disabled = done===fmUploadQueue.length;
        byID('upload-start').textContent = retry?'Retry and continue':'Upload Files';
      }
      list.replaceChildren();
      if (!fmUploadQueue.length) {
        list.insertAdjacentHTML('beforeend','<div class="fm-empty">No files selected yet.</div>');
        return;
      }
      fmUploadQueue.forEach(function(item, idx) {
        var row = div('fm-upload-item');
        var removeBtn = !fmUploadBusy && !item.done ? '<button type="button" aria-label="Remove queued file" class="fm-file-action fm-upload-remove" data-index="' + idx + '"><i data-lucide="x"></i></button>' : '';
        row.innerHTML = (
          '<div class="fm-upload-item-head">' +
            '<div>' +
              '<div class="fm-upload-name">' + fmEscape(item.file.name) + '</div>' +
              '<div class="fm-upload-meta">' + fmFormatSize(item.file.size) + ' • ' + fmEscape(item.status) + '</div>' +
            '</div>' +
            removeBtn +
          '</div>' +
          '<div class="fm-upload-bar"><span style="width:' + item.progress + '%"></span></div>'
        );
        list.append(row);
      });
      document.querySelectorAll('#fm-upload-list .fm-upload-remove').forEach(el => el.addEventListener('click', function() {
        var idx = Number(this.dataset.index);
        fmUploadQueue.splice(idx, 1);
        fmRenderUploadQueue();
      }));
      if (typeof lucide !== 'undefined') lucide.createIcons();
    }

    function fmUploadFailed(item, message) {
      item.failed = true;
      item.overwrite = false;
      item.offset = 0;
      item.progress = 0;
      item.status = message || 'Upload failed';
      fmUploadBusy = false;
      fmSetButtonLoading(one('#fm-upload-start'), false);
      fmRenderUploadQueue();
      fmUpdateStatusbar();
      fmToast(false, item.status);
    }

    function fmUploadNext(index) {
      if (index >= fmUploadQueue.length) {
        fmUploadBusy = false;
        fmSetButtonLoading(one('#fm-upload-start'), false);
        var skipped = fmUploadQueue.filter(function(item) { return item.status === 'Skipped'; }).length;
        if(skipped) window.panel.tell({kind:'warning',title:(fmUploadQueue.length-skipped)+' uploaded, '+skipped+' skipped'});
        else fmToast(true,'Upload completed');
        fmUpdateStatusbar();
        fmHideUploadModal();
        return;
      }
      var item = fmUploadQueue[index];
      if (item.done) return fmUploadNext(index + 1);
      if (!item.offset) item.progress = 0;
      var partBytes = 768 * 1024;
      var chunk = fm.dataset.chunks === 'yes' && item.file.size > partBytes;
      var offset = item.offset || 0;
      if (!offset) {
        if (chunk) item.uploadId = Array.from(window.crypto.getRandomValues(new Uint8Array(16)), function(b) { return b.toString(16).padStart(2, '0'); }).join('');
      }
      var end = chunk ? Math.min(offset + partBytes, item.file.size) : item.file.size;
      item.failed = false;
      item.status = 'Uploading';
      if (!offset) fmRenderUploadQueue();
      var fd = new FormData();
      fd.append('cmd', chunk ? 'upload-chunk' : 'upload');
      fd.append('target', item.target);
      if (item.overwrite) fd.append('overwrite', '1');
      if (chunk) {
        fd.append('upload_id', item.uploadId);
        fd.append('offset', offset);
        fd.append('total', item.file.size);
      }
      fd.append('_csrf', fmCsrf);
      fd.append('upload[]', chunk ? item.file.slice(offset, end) : item.file, item.file.name);
      // XMLHttpRequest exposes upload progress, including individual chunks.
      const xhr = new XMLHttpRequest();
      xhr.open('POST', fmUrl);
      xhr.responseType = 'json';
      xhr.setRequestHeader('Accept','application/json');
      xhr.timeout = 900000;
      xhr.onerror = xhr.onabort = () => fmUploadFailed(item,'Upload interrupted. Check the destination folder before retrying.');
      xhr.ontimeout = () => fmUploadFailed(item,'Upload timed out. Check the destination folder before retrying.');
      if (xhr.upload) {
            xhr.upload.addEventListener('progress', function(e) {
              if (!e.lengthComputable) return;
              item.progress = Math.max(1, Math.round((offset + (end - offset) * e.loaded / e.total) * 100 / Math.max(1, item.file.size)));
              const bar = byID('upload-list').children[index]?.querySelector('.fm-upload-bar span');
              if (bar) bar.style.width = item.progress+'%';
            });
          }

      xhr.onload = async function() {
        const data = xhr.response;
        const redirected = xhr.responseURL && new URL(xhr.responseURL).pathname === '/login';
        const response={status:xhr.status,redirected,url:xhr.responseURL,headers:{get:name=>xhr.getResponseHeader(name)}};
        if (redirected || xhr.status < 200 || xhr.status >= 300 || !data || data.ok===false) {
          return fmUploadFailed(item,window.panel.responseError(response,data).message);
        }
        if (chunk && end < item.file.size && !data.error && !data.conflict && data.next === end) {
          item.offset = end;
          return fmUploadNext(index);
        }
        item.offset = 0;
        if (data && data.conflict && !item.overwrite) {
          var dest = item.path.replace(/\/$/, '') + '/' + item.file.name;
          const prompt='Replace “' + dest + '”? The existing contents will be lost. Cancel to skip this file.';
          if (window.panel.ask ? await window.panel.ask(prompt,{title:'Replace file?',cta:'Replace'}) : window.confirm(prompt)) {
            item.overwrite = true;
            return fmUploadNext(index);
          }
          item.done = true;
          item.status = 'Skipped';
          item.progress = 0;
          return fmUploadNext(index + 1);
        }
        if (end < item.file.size || data.error || data.conflict || !Array.isArray(data.added) || data.added.length!==1) {
          const reason=data.notice?window.panel.responseError(response,data).message:data.error;
          return fmUploadFailed(item, reason || 'Upload failed verification. Check the destination folder before retrying.');
        }
        item.progress = 100;
        item.done = true;
        item.status = 'Done';
        fmRenderUploadQueue();
        fmUploadNext(index + 1);
      };
      xhr.send(fd);
    }

    function copyPath(path) {
      const manual = ()=>{
        if (byID('modal').getClientRects().length) return fmToast(false,'Select the path in Details and copy it manually.');
        fmShowModal({title:'Folder path',subtitle:'Select and copy this path.',cancelText:'Close',confirmText:'Done',
          body:'<input class="field" aria-label="Folder path" readonly value="'+fmEscape(path)+'">',onSubmit:fmHideModal});
      };
      if (!navigator.clipboard) return manual();
      navigator.clipboard.writeText(path).then(()=>fmToast(true,'Path copied'),manual);
    }

    function fmUpdateLocationPath() {
      const bar = byID('location-path');
      bar.title = folderPath();
      bar.replaceChildren();
      const names = ['Root', ...fmCwdPath.split('/').filter(Boolean)];
      const hidden = [];
      names.forEach((name,index)=>{
        const last = index === names.length-1;
        const crumb = document.createElement(last?'span':'button');
        crumb.textContent = name;
        crumb.title = index ? name : fmRootPath;
        if (!last) {
          crumb.type = 'button';
          crumb.setAttribute('aria-label',name);
          crumb.disabled = true;
          crumb.dataset.depth = index;
          if (!index) {
            crumb.disabled = !fmRootHash;
            crumb.onclick = ()=>fmOpen(fmRootHash);
          }
        }
        if (index && index < names.length-2) {
          if (!hidden.length) {
            const more = document.createElement('button');
            more.type = 'button';
            more.textContent = '…';
            more.setAttribute('aria-label','Ancestor folders');
            more.setAttribute('aria-haspopup','menu');
            more.onclick = ()=>menu(more,'Ancestor folders',hidden.map(c=>action(c.textContent,'folder',()=>c.click(),c.disabled)));
            bar.append(more);
          }
          crumb.hidden = true;
          hidden.push(crumb);
        }
        bar.append(crumb);
      });
    }

    // Put each branch immediately below its parent. Load siblings' children
    // only on expansion, and ignore stale replies after changing directory.
    function fmRenderTree() {
      const parts = fmCwdPath.split('/').filter(Boolean);
      branches.replaceChildren();
      function branch(parent,entry,depth,onPath) {
        const item = div('fm-branch'), line = div('fm-tree-item'), children = div('fm-children');
        const toggle = document.createElement('button'), link = document.createElement('button');
        toggle.type = link.type = 'button';
        toggle.innerHTML = icon('chevron-right');
        toggle.setAttribute('aria-label','Toggle '+entry.name);
        toggle.setAttribute('aria-expanded','false');
        link.innerHTML = icon(depth?fmSidebarIcon(entry.name):'hard-drive')+'<span>'+fmEscape(entry.name)+'</span>';
        link.title = entry.name;
        link.onclick = ()=>fmOpen(entry.hash);
        if (onPath && depth === parts.length) link.setAttribute('aria-current','location');
        line.append(toggle,link);
        children.hidden = true;
        item.append(line,children);
        parent.append(item);
        let loaded = false;
        function expand() {
          children.hidden = !children.hidden;
          toggle.setAttribute('aria-expanded',String(!children.hidden));
          if (loaded || children.hidden) return;
          loaded = true;
          fmApi({cmd:'tree',target:entry.hash}, data=>{
            if (!item.isConnected) return;
            const dirs = (data.tree||[]).filter(f=>f.mime==='directory' && f.hash && f.hash!==entry.hash && (showHidden || !f.name.startsWith('.') || onPath && f.name===parts[depth]));
            dirs.sort(byName);
            const currentFiles = editing && entry.hash===fmCwd ? folderFiles.filter(f=>
              f.mime!=='directory' && fmIsText(f.name,f.mime) && (showHidden || !f.name.startsWith('.'))).sort(byName):[];
            if (!dirs.length && !currentFiles.length) toggle.disabled = true;
            for (const dir of dirs) {
              const active = onPath && dir.name === parts[depth];
              if (active) {
                const crumb = byID('location-path').querySelector('[data-depth="'+(depth+1)+'"]');
                if (crumb) {
                  crumb.disabled = false;
                  crumb.onclick = ()=>fmOpen(dir.hash);
                }
              }
              branch(children,dir,depth+1,active);
            }
            for(const file of currentFiles){
              const button=document.createElement('button');
              button.type='button';
              button.className='fm-tree-file';
              button.innerHTML=icon(fileIcon(file))+'<span>'+fmEscape(file.name)+'</span>';
              button.title=file.name;
              button.dataset.hash=file.hash;
              if(file.hash===activeDoc?.hash)button.setAttribute('aria-current','true');
              button.onclick=()=>fmEdit(file);
              children.append(button);
            }
            lucide.createIcons();
          },()=>{
            loaded = false;
            toggle.setAttribute('aria-expanded','false');
            children.hidden = true;
            toggle.title = 'Unable to load folders. Try again.';
          },{silentError:true});
        }
        toggle.onclick = expand;
        if (onPath) expand();
      }
      branch(branches,{name:'Root',hash:fmRootHash},0,true);
      lucide.createIcons();
    }

    function fmSidebarIcon(name) {
      var lower = (name || '').toLowerCase();
      if (lower === 'htdocs' || lower === 'public' || lower === 'public_html' || lower === 'www') return 'globe';
      if (lower === 'src' || lower === 'app' || lower === 'api' || lower === 'routes') return 'file-code-2';
      if (lower === 'config' || lower === '.deploycp') return 'settings-2';
      if (lower === 'storage' || lower === 'cache' || lower === 'tmp' || lower === 'temp') return 'database';
      if (lower === 'logs' || lower === 'log') return 'scroll-text';
      if (lower === 'uploads' || lower === 'media' || lower === 'assets' || lower === 'images') return 'image';
      if (lower === 'node_modules' || lower === 'vendor' || lower === 'bin') return 'package';
      if (lower === 'ssl' || lower === 'certs' || lower === 'certificates') return 'shield-check';
      return 'folder';
    }

    function fileIcon(file) {
      if (file.mime === 'directory') return 'folder';
      if (fmIsArchive(file)) return 'file-archive';
      if (file.mime?.startsWith('image/')) return 'image';
      if (/^(dockerfile|(?:docker-)?compose[.])/i.test(file.name)) return 'container';
      const type = getLang(file.name);
      const icons = {php:'file-code-2',javascript:'braces',typescript:'braces',python:'terminal',
        go:'code-xml',json:'file-json',yaml:'list-tree',ini:'settings-2',sql:'database',markdown:'file-text'};
      return icons[type] || (fmIsText(file.name,file.mime)?'file-text':'file');
    }

    const collator = new Intl.Collator(undefined,{numeric:true,sensitivity:'base'});
    function byName(a,b) { return collator.compare(a.name,b.name); }

    function sortFiles(key) {
      direction = sortBy === key ? -direction : key==='name'?1:-1;
      sortBy = key;
      fmRenderFiles();
    }
    // Retain rows only for their original listing. A refresh supplies new objects.
    const rowCache = new WeakMap();
    function fmRenderFiles() {
      const query = search.value.toLowerCase();
      fmVisibleFiles = folderFiles.filter(f=>(showHidden || !f.name.startsWith('.')) &&
        (fileFilter==='all'||(f.mime==='directory')===(fileFilter==='folders')) && f.name.toLowerCase().includes(query));
      fmVisibleFiles.sort((a,b)=>{
        const group = Number(b.mime==='directory')-Number(a.mime==='directory');
        const delta = sortBy==='name'?byName(a,b):(a[sortBy]||0)-(b[sortBy]||0);
        return group || direction*delta || byName(a,b);
      });
      for (const button of fm.querySelectorAll('[data-sort]')) {
        const key = button.dataset.sort;
        button.textContent = sortLabels[key]+(key===sortBy?(direction>0?' ↑':' ↓'):'');
      }
      byID('sort').setAttribute('aria-label','Sort files by '+sortLabels[sortBy]+(direction>0?', ascending':', descending'));
      rows.replaceChildren();
      if (!fmVisibleFiles.length) {
        const empty = div('fm-empty');
        const filtered=!!folderFiles.length||!!query||fileFilter!=='all';
        empty.innerHTML=icon(filtered?'search':'folder-open')+'<strong>'+(filtered?'No matching items':'This folder is empty')+'</strong>';
        const button=document.createElement('button');
        button.type='button';
        button.textContent=filtered?'Show all items':'Upload files';
        button.onclick=filtered?()=>{search.value='';showHidden=true;setFilter('all');fmRenderTree()}:fmOpenUploadModal;
        empty.append(button);
        rows.append(empty);
      }
      let newRows = false;
      for (const file of fmVisibleFiles) {
        const cached = rowCache.get(file);
        if (cached) {
          rows.append(cached);
          continue;
        }
        const row = div('fm-file-row'), dir = file.mime === 'directory';
        row.file = file;
        row.innerHTML = '<label class="fm-check"><input type="checkbox" aria-label="Select '+fmEscape(file.name)+'"></label>'+
          '<div class="fm-file-name">'+icon(fileIcon(file))+'<button type="button"><span>'+fmEscape(file.name)+'</span></button></div>'+
          '<span class="fm-file-size">'+(dir?'—':fmFormatSize(file.size))+'</span>'+
          '<span class="fm-file-owner">'+fmEscape((file.owner||'—')+':'+(file.group||'—'))+'</span>'+
          '<span class="fm-file-perms">'+fmEscape(file.perms||'—')+'</span>'+
          '<span class="fm-file-date">'+fmFormatDate(file.ts)+'</span>'+
          '<button type="button" class="fm-actions-menu" aria-label="Actions for '+fmEscape(file.name)+'" aria-haspopup="menu">'+icon('ellipsis')+'</button>';
        const shortcuts=div('fm-quick');
        shortcuts.innerHTML='<button type="button" data-quick="rename" aria-label="Rename '+fmEscape(file.name)+'" title="Rename">'+icon('pencil')+'</button>'+
          (dir?'':'<button type="button" data-quick="download" aria-label="Download '+fmEscape(file.name)+'" title="Download">'+icon('download')+'</button>');
        row.append(shortcuts);
        row.dataset.kind=fileIcon(file);
        const name = row.querySelector('.fm-file-name button');
        name.title = file.name;
        if (dir) row.classList.add('is-folder');
        rowCache.set(file,row);
        newRows = true;
        rows.append(row);
      }
      rows.parentElement.scrollTop = 0;
      if (newRows) lucide.createIcons();
      fmSyncSelectionUI();
    }

    function openItem(file) {
      if (file.mime==='directory') return fmOpen(file.hash);
      if (!canAct()) return;
      if (fmIsText(file.name,file.mime)) fmEdit(file);
      else download(file);
    }
    function download(file) {
      window.open(fmUrl+'?cmd=file&target='+encodeURIComponent(file.hash)+'&download=1','_blank','noopener');
    }
    rows.addEventListener('click',e=>{
      const row = e.target.closest('.fm-file-row');
      if (!row || e.target.closest('.fm-rename-input')) return;
      const file = row.file;
      const quick=e.target.closest('[data-quick]');
      if(quick && !canAct())return;
      if(quick)return quick.dataset.quick==='rename'?fmStartRename(row):download(file);
      if (e.target.closest('.fm-actions-menu')) return showActions(row);
      if (e.target.closest('.fm-check')) {
        if (e.target.matches('input')) e.shiftKey?fmSelectRange(file):fmToggleSelection(file);
        return;
      }
      if (e.shiftKey) fmSelectRange(file);
      else if (e.metaKey || e.ctrlKey) fmToggleSelection(file);
      else if (e.target.closest('.fm-file-name')) {
        if (e.detail<2) openItem(file);
      } else fmSelectOnly(file);
      if(row.isConnected)row.querySelector('.fm-file-name button')?.focus({preventScroll:true});
    });
    rows.addEventListener('dblclick',e=>{
      const row = e.target.closest('.fm-file-row');
      if (row && !e.target.closest('button,input,label,.fm-file-name')) openItem(row.file);
    });

    var folderRequest = 0;
    function fmOpen(hash,returnTo,visit=-1) {
      if (writing || fmUploadBusy || openingEditor || closing) return;
      pathEntry(false);
      collapseTree();
      const request = ++folderRequest;
      const target = hash || fmCwd;
      opening = true;
      warning.hidden = true;
      document.dispatchEvent(new Event('file-menu-close'));
      fmUpdateStatusbar();
      function failed(message,data) {
        if (request !== folderRequest) return;
        opening = false;
        retryFolder = target;
        if (data?.status===401 || data?.status===403 || data?.details?.login) {
          fmRootHash = fmCwd = fmCwdParent = '';
          fmCwdPath = '/';
          fmClipboard = null;
          history.length=0;historyIndex=-1;
          fmVisibleFiles = folderFiles = [];
          rows.replaceChildren();
          branches.replaceChildren();
          fmUpdateLocationPath();
          fmClearSelection();
          retryFolder = '';
        }
        warning.querySelector('span').textContent = fmCwd?'Could not open folder. Still showing '+fmCwdPath+'.':'Could not open folder. Check your access.';
        warning.hidden = false;
        fmUpdateStatusbar();
      }
      const params = {cmd:'open',target};
      if (!target) params.init = '1';
      fmApi(params,data=>{
        if (request !== folderRequest) return;
        if (data.files===null) data.files=[];
        if (!data.cwd?.hash || (target && target!==data.cwd.hash) || !Array.isArray(data.files) || data.files.some(f=>!f?.hash||typeof f.name!=='string')) return failed();
        if (fmCwd !== data.cwd.hash) {
          search.value = '';
          fileFilter='all';
          byID('sort').classList.remove('is-filtered');
        }
        // Only successful opens advance history. Never record refreshes or stale replies.
        if(visit>=0 && history[visit]===data.cwd.hash)historyIndex=visit;
        else if(history[historyIndex]!==data.cwd.hash){
          history.splice(historyIndex+1,Infinity,data.cwd.hash);
          if(history.length>100)history.shift();
          historyIndex=history.length-1;
        }
        fmCwd = data.cwd.hash;
        if (!fmRootHash && (!data.options?.path || data.options.path==='/')) fmRootHash = fmCwd;
        fmCwdParent = data.cwd.phash || '';
        fmCwdPath = '/'+(data.options?.path||'').split('/').filter(Boolean).join('/');
        folderFiles = data.files.filter(f=>!f.volumeid);
        // Clipboard hashes refer to paths. Drop stale references after a
        // rename or deletion, including changes to a parent folder.
        if (fmClipboard) {
          const prefix = fmCwdPath==='/'?'/':fmCwdPath+'/';
          if (fmClipboard.source===fmCwdPath) {
            const present = new Set(folderFiles.map(f=>f.hash));
            if (fmClipboard.targets.some(hash=>!present.has(hash))) fmClipboard=null;
          } else if (fmClipboard.source.startsWith(prefix)) {
            const child = fmClipboard.source.slice(prefix.length).split('/')[0];
            if (!folderFiles.some(f=>f.mime==='directory' && f.name===child)) fmClipboard=null;
          }
        }
        opening = false;
        fmClearSelection();
        fmUpdateLocationPath();
        fmRenderFiles();
        fmRenderTree();
        if (returnTo && !editing && fm.getClientRects().length && (document.activeElement===document.body||fm.contains(document.activeElement))) {
          const file = fmVisibleFiles.find(f=>f.hash===returnTo.hash);
          (rowCache.get(file)?.querySelector(returnTo.selector) || search).focus();
        }
      },failed,{silentError:true});
    }
    function action(label,icon,run,disabled=false) { return {label,icon,run,disabled}; }
    function menu(anchor,title,items,event) {
      const point = event && new DOMRect(event.clientX,event.clientY,0,0);
      const detail = {anchor,title,items,point};
      if (document.dispatchEvent(new CustomEvent('file-menu',{detail,cancelable:true}))) {
        fmToast(false,'File actions are unavailable. Reload the panel.');
      }
    }
    function details(file) {
      const path = itemPath(file);
      const size = file.mime==='directory'?'—':fmFormatSize(file.size);
      const fields = [
        ['Name',file.name],['Path',path],['Type',file.mime],['Size',file.size>=1024?size+' ('+file.size.toLocaleString()+' bytes)':size],
        ['Modified',fmFormatDate(file.ts)],['Owner',file.owner],['Group',file.group],['Permissions',file.perms]
      ];
      fmShowModal({title:'Details',cancelText:'Close',confirmText:'Copy path',
        body:'<dl class="fm-details">'+fields.map(([key,value])=>'<dt>'+key+'</dt><dd>'+fmEscape(value||'—')+'</dd>').join('')+'</dl>',
        onSubmit:()=>copyPath(path)});
    }
    const createActions = [
      action('New File','file-plus',()=>fmShowCreateModal('file')),
      action('New Folder','folder-plus',()=>fmShowCreateModal('folder'))
    ];
    function showActions(row,event) {
      if (!canAct()) return;
      if (!row) {
        return menu(byID('new'),'Folder actions',[
          ...createActions,action('Upload','upload',fmOpenUploadModal),
          action('Select All','list-checks',fmSelectAllVisible,!fmVisibleFiles.length),
          action('Paste','clipboard-paste',()=>fmPaste(fmCwd),!fmClipboard)
        ],event);
      }
      const file = row.file;
      // Preserve right-click selection. Opening an ellipsis must not shift
      // its row or replace another selection before a command is chosen.
      if (event && !fmSelectedMap[file.hash]) fmSelectOnly(file);
      const selected = fmSelectedMap[file.hash]?fmSelectedFiles():[file];
      const items = [];
      const many = selected.length>1;
      const suffix = many?' Selected':'';
      if (!many) {
        if (file.mime==='directory') items.push(action('Open','folder-open',()=>openItem(file)));
        else {
          if (fmIsText(file.name,file.mime)) items.push(action('Edit','pencil',()=>fmEdit(file)));
          items.push(action('Download','download',()=>download(file)));
        }
        items.push(action('Details','info',()=>details(file)));
      }
      items.push(action('Copy'+suffix,'copy',()=>fmSetClipboard(selected,false)),
        action('Cut'+suffix,'scissors',()=>fmSetClipboard(selected,true)),
        action('Paste Here','clipboard-paste',()=>fmPaste(fmDestinationHash(file)),!fmClipboard));
      if (!many) items.push(action('Rename','type',()=>fmStartRename(row)),
        action('Change Permissions','shield',()=>fmShowPermissionsModal(file)));
      items.push(action('Compress'+suffix,'archive',()=>fmShowCompressModal(selected)));
      if (!many && fmIsArchive(file)) items.push(action('Extract','package-open',()=>fmExtractArchive(file)));
      items.push(action('Delete'+suffix,'trash-2',()=>fmConfirmDelete(selected)));
      menu(row.querySelector('.fm-actions-menu'),'File actions',items,event);
    }
    fm.addEventListener('contextmenu',e=>{
      if (editing || e.target.closest('input,textarea')) return;
      e.preventDefault();
      showActions(e.target.closest('.fm-file-row'),e);
    });
    document.addEventListener('platform-section',()=>{
      if(fm.getClientRects().length)return;
      openingEditor=null;
      fmUpdateStatusbar();
      if(documents.size || editing)queueMicrotask(leaveWorkspace);
    });

    function fmStartRename(row) {
      var file = row.file;
      var name = row.querySelector('.fm-file-name button');
      if (!name || !canAct() || needsClose([itemPath(file)])) return;
      var old = file.name;
      const input = document.createElement('input');
      input.className='fm-rename-input';
      input.setAttribute('aria-label','Rename '+old);
      input.value=old;
      name.replaceWith(input);
      input.focus(); input.select();
      input.addEventListener('blur', function() {
        var newName = input.value.trim();
        input.replaceWith(name);
        if (!newName || newName === old) return;
        fmApi({ cmd: 'rename', target: file.hash, name: newName }, function() {
          fmOpen(fmCwd);
          fmToast(true, 'Renamed');
        });
      }, {once:true});
      input.addEventListener('keydown', function(e) {
        if (e.key !== 'Enter' && e.key !== 'Escape') return;
        e.preventDefault();
        if (e.key === 'Escape') input.value = '';
        this.blur();
        name.focus({preventScroll:true});
      });
    }

    byID('new').onclick = e=>menu(e.currentTarget,'New',createActions);
    byID('copy-path').onclick = ()=>copyPath(folderPath());
    function collapseTree() {
      if (!tree.classList.contains('fm-tree-open')) return false;
      tree.classList.remove('fm-tree-open');
      byID('toggle-tree').setAttribute('aria-pressed','false');
      return true;
    }
    fm.addEventListener('pointerdown',e=>{
      if (!tree.contains(e.target) && !e.target.closest('#fm-toggle-tree,#fm-editor-tree')) collapseTree();
    });
    byID('toggle-tree').onclick = e=>{
      tree.classList.toggle(fm.clientWidth<=700?'fm-tree-open':'fm-tree-toggle');
      e.currentTarget.setAttribute('aria-pressed',String(tree.getClientRects().length>0));
    };
    byID('editor-tree').onclick=()=>byID('toggle-tree').click();
    byID('collapse').onclick=()=>{
      for(const toggle of branches.querySelectorAll('[aria-expanded=true]'))toggle.click();
    };
    byID('history-back').onclick=()=>fmOpen(history[historyIndex-1],null,historyIndex-1);
    byID('history-forward').onclick=()=>fmOpen(history[historyIndex+1],null,historyIndex+1);

    const pathInput=byID('enter-path');
    function pathEntry(open){
      pathInput.hidden=!open;
      byID('location-path').hidden=open;
      if(open){pathInput.value=fmCwdPath;pathInput.select()}
    }
    byID('edit-path').onclick=()=>pathEntry(pathInput.hidden);
    pathInput.onkeydown=e=>{
      if(e.key==='Escape'){e.preventDefault();pathEntry(false);byID('edit-path').focus()}
      if(e.key!=='Enter')return;
      e.preventDefault();
      const value=pathInput.value, root=fmRootPath.replace(/\/$/,'');
      const rel=root && (value===root || value.startsWith(root+'/'))?value.slice(root.length):value;
      if(!value || rel.split('/').some(p=>p==='.'||p==='..') || rel.includes(String.fromCharCode(0))){
        return fmToast(false,'Enter a folder under the site root without . or .. segments.');
      }
      // Use the existing elFinder format. The server resolves and authorizes the target.
      const path='/'+rel.split('/').filter(Boolean).join('/');
      const hash=btoa(Array.from(new TextEncoder().encode(path),n=>String.fromCharCode(n)).join('')).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');
      fmOpen(path==='/'?fmRootHash:'l1_'+hash);
    };
    byID('paste').onclick = ()=>fmPaste(fmCwd);
    byID('cancel-paste').onclick = ()=>{fmClipboard=null;fmUpdateStatusbar();};
    byID('bulk').onclick = e=>{
      const selected = fmSelectedFiles();
      if (!selected.length || !canAct()) return;
      switch (e.target.closest('button')?.dataset.bulk) {
        case 'copy': fmSetClipboard(selected,false); break;
        case 'cut': fmSetClipboard(selected,true); break;
        case 'compress': fmShowCompressModal(selected); break;
        case 'delete': fmConfirmDelete(selected); break;
        case 'clear': fmClearSelection(); break;
      }
    };
    selectAll.onchange = ()=>selectAll.checked?fmSelectAllVisible():fmClearSelection();
    byID('btn-refresh').onclick = ()=>fmOpen(fmCwd);
    byID('btn-back').onclick = ()=>{if (fmCwdParent) fmOpen(fmCwdParent);};
    warning.querySelector('button').onclick = ()=>fmOpen(retryFolder);
    search.oninput = ()=>{
      fmClearSelection();
      fmRenderFiles();
    };
    for (const button of fm.querySelectorAll('[data-sort]')) button.onclick = ()=>sortFiles(button.dataset.sort);
    function setFilter(key){
      fileFilter=key;
      fmClearSelection();
      byID('sort').classList.toggle('is-filtered',key!=='all');
      byID('hidden').setAttribute('aria-pressed',String(showHidden));
      fmRenderFiles();
    }
    byID('hidden').onclick=()=>{showHidden=!showHidden;setFilter(fileFilter);fmRenderTree()};
    byID('sort').onclick = e=>menu(e.currentTarget,'Filter and sort',[
      ...Object.entries({all:'All items',files:'Files only',folders:'Folders only'}).map(([key,label])=>
        action(label,key===fileFilter?'check':'list-filter',()=>setFilter(key))),
      ...Object.keys(sortLabels).map(key=>action(sortLabels[key],key!==sortBy?'arrow-down-up':direction===1?'arrow-up':'arrow-down',()=>sortFiles(key)))
    ]);
    rows.addEventListener('keydown',e=>{
      const row = e.target.closest('.fm-file-row');
      if (!row || e.target.classList.contains('fm-rename-input') || e.isComposing || e.altKey || e.ctrlKey || e.metaKey) return;
      if (e.key==='ArrowUp'||e.key==='ArrowDown') {
        e.preventDefault();
        const next = e.key==='ArrowUp'?row.previousElementSibling:row.nextElementSibling;
        next?.querySelector('.fm-file-name button')?.focus();
        if (next && e.shiftKey) {
          if (!fmLastSelectedHash) fmLastSelectedHash = row.file.hash;
          fmSelectRange(next.file);
        } else if(next)fmClearSelection();
      } else if (e.key==='Enter' && e.target.matches('input[type=checkbox]')) {
        e.preventDefault();
        openItem(row.file);
      } else if (e.key==='F2' && canAct() && !e.repeat) {
        e.preventDefault();
        fmStartRename(row);
      } else if (e.key==='ContextMenu' || (e.key==='F10' && e.shiftKey)) {
        e.preventDefault();
        showActions(row);
      }
    });

    // Recalculate the available space when the platform header wraps.
    const layout = new ResizeObserver(()=>{
      if (!fm.clientHeight) return;
      if (fm.clientWidth>700) collapseTree();
      search.placeholder = search.clientWidth<112?'Search':'Search this folder';
      if (!document.body.classList.contains('pm-fullscreen')) {
        const offset = Math.ceil(fm.getBoundingClientRect().top+window.scrollY)+12;
        fm.style.setProperty('--fm-offset',offset+'px');
      }
      byID('toggle-tree').setAttribute('aria-pressed',String(tree.getClientRects().length>0));
    });
    layout.observe(fm);
    if (one('.pm-heading')) layout.observe(one('.pm-heading'));

    // Keep browser clipboard and editing commands native in text fields, Monaco and dialogs.
    let fileFocus=false;
    function trackFocus(e){fileFocus=fm.contains(e.target)}
    for(const type of ['pointerdown','focusin'])document.addEventListener(type,trackFocus,true);
    function workspaceKey(e){
      if(e.defaultPrevented || e.isComposing || !fm.getClientRects().length ||
          Array.from(document.querySelectorAll('dialog[open],[role=dialog],[role=alertdialog],[role=menu],[role=listbox],#fm-context'))
            .some(node=>node.getClientRects().length && !editorBody.contains(node)))return false;
      return fm.contains(e.target) || (fileFocus && e.target===document.body);
    }
    function fileKey(e){
      return !editing && workspaceKey(e) &&
        !e.target.closest('input:not([type=checkbox]),textarea,select,[contenteditable],.monaco-editor');
    }
    function keyFiles(target){
      const row=target.closest('.fm-file-row');
      return fmSelectedOrder.length?fmSelectedFiles():row?[row.file]:[];
    }
    document.addEventListener('keydown',e=>{
      if(!fileKey(e) || e.altKey)return;
      const mod=e.metaKey||e.ctrlKey;
      const key=e.key.toLowerCase();
      if(key==='escape'){
        if(collapseTree())return e.preventDefault();
        if(fmSelectedOrder.length){e.preventDefault();fmClearSelection()}
        else if(fmClipboard){e.preventDefault();byID('cancel-paste').click()}
        return;
      }
      if(mod && !e.shiftKey && key==='a'){e.preventDefault();fmSelectAllVisible();return}
      if(!canAct() || e.repeat){
        if(mod && !e.shiftKey && ['c','x','v'].includes(key) && !window.getSelection()?.toString())e.preventDefault();
        return;
      }
      const selected=keyFiles(e.target);
      if(mod && !e.shiftKey && (key==='c'||key==='x') && selected.length && !window.getSelection()?.toString()){
        e.preventDefault();fmSetClipboard(selected,key==='x');
      }else if(mod && !e.shiftKey && key==='v' && fmClipboard){
        e.preventDefault();fmPaste(fmCwd);
      }else if((mod && e.shiftKey && key==='n') || (!mod && !e.shiftKey && key==='f7')){
        e.preventDefault();fmShowCreateModal('folder');
      }else if((key==='delete'&&!mod || e.metaKey&&key==='backspace') && selected.length){
        e.preventDefault();fmConfirmDelete(selected);
      }else if(key==='f2' && selected.length===1 && !e.target.closest('.fm-file-row')){
        e.preventDefault();fmStartRename(rowCache.get(selected[0]));
      }
    });
    // Some browsers dispatch clipboard events directly (including the Edit menu).
    for(const type of ['copy','cut'])document.addEventListener(type,e=>{
      if(!fileKey(e)||!canAct()||window.getSelection()?.toString())return;
      const files=keyFiles(e.target);
      if(files.length){e.preventDefault();fmSetClipboard(files,type==='cut')}
    });
    document.addEventListener('paste',e=>{
      const queued=byID('upload-modal').contains(e.target) && !one('[role=alertdialog]');
      if(!queued && !fileKey(e))return;
      if(!canAct())return;
      if(e.clipboardData?.files.length){
        e.preventDefault();
        stageFiles(e.clipboardData);
      }else if(!queued && fmClipboard){
        e.preventDefault();fmPaste(fmCwd);
      }
    });
    byID('keys').onclick=()=>{
      const mod=/Mac|iPhone|iPad/.test(navigator.platform)?'⌘':'Ctrl';
      const keys=editing?[
        ['Save',mod+' S'],['Find',mod+' F'],['Replace',mod==='⌘'?'⌥ ⌘ F':'Ctrl H'],['Go to line','Ctrl G'],
        ['Copy / cut / paste text',mod+' C / X / V'],['Undo / redo',mod+' Z / '+mod+' Shift Z'],['Close active file','Esc']
      ]:[
        ['Copy / cut / paste',mod+' C / X / V'],['Select all visible',mod+' A'],['Move / extend selection','↑ ↓ / Shift ↑ ↓'],
        ['Open','Enter'],['Rename','F2'],['New folder','F7 / '+mod+' Shift N'],['Actions','Shift F10'],
        ['Delete with confirmation',mod==='⌘'?'⌘ Backspace':'Delete'],['Clear selection','Esc']
      ];
      fmShowModal({title:'Keyboard shortcuts',subtitle:editing?'Code editor':'File Manager · Browser shortcuts may take priority.',
        body:'<dl class="fm-details">'+keys.map(([text,key])=>'<dt>'+text+'</dt><dd><kbd>'+key+'</kbd></dd>').join('')+'</dl>',
        cancelText:false,confirmText:'Done',onSubmit:fmHideModal});
    };

    one('#fm-btn-upload').addEventListener('click', function() {
      fmOpenUploadModal();
    });
    one('#fm-upload-input').addEventListener('change', function() {
      if (this.files && this.files.length) fmQueueFiles(this.files);
      this.value = '';
    });
    document.querySelectorAll('#fm-upload-close, #fm-upload-cancel').forEach(el => el.addEventListener('click', fmHideUploadModal));
    one('#fm-upload-start').addEventListener('click', function() {
      if (!fmUploadQueue.length || fmUploadBusy) {
        if (!fmUploadQueue.length) fmToast(false, 'Select files first');
        return;
      }
      fmUploadBusy = true;
      fmUpdateStatusbar();
      fmSetButtonLoading(this, true, 'Uploading...');
      fmSetBusy('Uploading files...');
      fmUploadNext(0);
    });
    one('#fm-upload-dropzone').addEventListener('click', function() { one('#fm-upload-input').click(); });
    function acceptDrop(event) {
      if (!event.dataTransfer.types.includes('Files')) return;
      event.preventDefault();
      event.stopPropagation();
      const drop = event.type==='drop';
      const inQueue = event.currentTarget===byID('upload-modal');
      if (!inQueue && (editing || one('[role=dialog],[role=alertdialog]'))) return;
      if (inQueue) byID('upload-dropzone').classList.toggle('is-dragover',!drop);
      else fm.classList.toggle('fm-dragging',!drop);
      if (!drop) return;
      if (!canAct()) return fmToast(false,'Wait for the current operation to finish.');
      stageFiles(event.dataTransfer);
    }
    function stageFiles(transfer){
      if (Array.from(transfer.items).some(i=>i.webkitGetAsEntry?.()?.isDirectory)) {
        return fmToast(false,'Upload individual files or compress the folder first.');
      }
      if (!byID('upload-modal').getClientRects().length) fmOpenUploadModal();
      fmQueueFiles(transfer.files);
    }
    for (const zone of [fm,byID('upload-modal')]) {
      zone.addEventListener('dragover',acceptDrop);
      zone.addEventListener('dragleave',e=>{
        if (!zone.contains(e.relatedTarget)) {
          fm.classList.remove('fm-dragging');
          byID('upload-dropzone').classList.remove('is-dragover');
        }
      });
      zone.addEventListener('drop',acceptDrop);
    }

    const editorLimit=256*1024;
    const editorLimitMessage='The editor supports up to 256 KiB. Download larger files and upload your changes.';
    const editorBody=byID('editor-body'), tabStrip=byID('tabs');
    const dirty=doc=>doc.model.getAlternativeVersionId()!==doc.saved;
    const hasEdits=()=>Array.from(documents.values()).some(dirty);
    let refreshAfterEdit=false;
    window.addEventListener('beforeunload',event=>{
      if(!hasEdits() && !fmUploadBusy && !writing)return;
      event.preventDefault();event.returnValue='';
    });

    function updateEditorStatus(){
      const doc=activeDoc;
      byID('editor-status').textContent=doc?.message || (doc && dirty(doc)?'Unsaved changes':doc?'Editor limit · 256 KiB':'');
      byID('editor-status').classList.toggle('fm-dirty',!!doc&&dirty(doc));
      byID('editor-status').classList.toggle('fm-error',!!doc?.failed);
      const path=doc?.path || folderPath();
      const subtitle=byID('editor-subtitle');
      if(subtitle.title!==path){
        subtitle.title=path;
        subtitle.firstElementChild.textContent=path;
      }
      byID('editor-path').disabled=!doc;
      byID('find').disabled=!doc;
      byID('tab-count').textContent=documents.size;
      byID('tab-count').hidden=!documents.size;
      if(doc){
        doc.tab.classList.toggle('fm-dirty',dirty(doc));
        doc.tab.querySelector('button').title=doc.path+(dirty(doc)?' · Unsaved changes':'');
        const {insertSpaces,tabSize}=doc.model.getOptions();
        byID('indent').textContent=(insertSpaces?'Spaces: ':'Tab size: ')+tabSize;
        byID('language').textContent=doc.model.getLanguageId();
        byID('eol').textContent=doc.model.getEOL()==='\r\n'?'CRLF':'LF';
      }
    }

    function showWorkspace(code,restore){
      const changed=editing!==code;
      editing=code;
      collapseTree();
      byID('code').setAttribute('aria-pressed',String(code));
      byID('browse').setAttribute('aria-pressed',String(!code));
      byID('editor-overlay').hidden=one('.fm-editor-head').hidden=!code;
      one('.fm-toolbar').hidden=one('.fm-main').hidden=one('.fm-footer').hidden=code;
      byID('editor-empty').hidden=!!activeDoc;
      editorBody.hidden=!activeDoc;
      byID('editor-foot').hidden=!code||!activeDoc;
      if(changed && fmCwd){
        if(fm.getClientRects().length){
          if(code || !refreshAfterEdit)fmRenderTree();
        }else if(!code){
          // Leave the folder tree intact across Back and Forward. Only editor
          // mode includes individual file links beneath the current folder.
          for(const file of branches.querySelectorAll('.fm-tree-file'))file.remove();
        }
      }
      updateEditorStatus();
      fmUpdateStatusbar();
      if(code && activeDoc){
        fmMonaco.layout();
        fmMonaco.focus();
      }else if(!code && fm.getClientRects().length){
        if(refreshAfterEdit && !opening && !writing){
          refreshAfterEdit=false;
          fmOpen(fmCwd,restore);
        }else if(restore){
          const file=folderFiles.find(f=>f.hash===restore.hash);
          (rowCache.get(file)?.querySelector(restore.selector)||search).focus();
        }
      }
    }
    byID('browse').onclick=()=>showWorkspace(false);
    byID('code').onclick=()=>showWorkspace(true);
    byID('editor-path').onclick=()=>copyPath(activeDoc.path);

    function updatePosition(){
      const p=fmMonaco?.getPosition();
      if(p)byID('line').textContent='Ln '+p.lineNumber+', Col '+p.column;
    }
    function activate(doc){
      if(openingEditor || writing || closing || !documents.has(doc.hash))return;
      if(activeDoc!==doc){
        if(activeDoc)activeDoc.state=fmMonaco.saveViewState();
        activeDoc=doc;
        fmMonaco.setModel(doc.model);
        if(doc.state)fmMonaco.restoreViewState(doc.state);
      }
      for(const entry of documents.values())entry.tab.firstElementChild.setAttribute('aria-pressed',String(doc===entry));
      for(const b of branches.querySelectorAll('[data-hash]'))b.setAttribute('aria-current',String(b.dataset.hash===doc.hash));
      showWorkspace(true);
      const left=doc.tab.offsetLeft;
      if(left<tabStrip.scrollLeft)tabStrip.scrollLeft=left;
      else if(left+doc.tab.offsetWidth>tabStrip.scrollLeft+tabStrip.clientWidth)tabStrip.scrollLeft=left+doc.tab.offsetWidth-tabStrip.clientWidth;
      updatePosition();
    }
    // Holding Escape should never cascade through several tabs.
    editorBody.addEventListener('keydown',event=>{
      if(event.key==='Escape' && (event.repeat || event.isComposing))event.stopPropagation();
    },true);
    function createEditor(){
      fmMonaco=monaco.editor.create(editorBody,{
        model:null,theme:editorTheme(),fontSize:settings.fontSize,fontFamily:'"JetBrains Mono", monospace',
        minimap:{enabled:settings.minimap},lineNumbersMinChars:3,folding:window.innerWidth>600,
        // Keep selection highlighting. Monaco 0.52's delayed cursor highlighter
        // rejects pending work when switching between models.
        occurrencesHighlight:'off',selectionHighlight:true,
        glyphMargin:false,scrollBeyondLastLine:false,wordWrap:settings.wordWrap,automaticLayout:true,
        tabSize:2,renderWhitespace:'selection',bracketPairColorization:{enabled:true},padding:{top:10,bottom:10}
      });
      document.fonts.load('13px "JetBrains Mono"').then(()=>monaco.editor.remeasureFonts()).catch(()=>{});
      fmMonaco.onDidChangeCursorPosition(updatePosition);
      fmMonaco.onDidChangeModelContent(()=>{
        if(!activeDoc)return;
        if(!writing){activeDoc.message='';activeDoc.failed=false}
        updateEditorStatus();
      });
      // Scope shortcuts to this editor. An unscoped Monaco command also binds in
      // the Nginx editor and survives closing the last file.
      const save=fmMonaco.addAction({
        id:'deploycp.save',label:'Save file',keybindings:[monaco.KeyMod.CtrlCmd|monaco.KeyCode.KeyS],
        run:()=>byID('editor-save').click()
      });
      const close=fmMonaco.addAction({
        id:'deploycp.close',label:'Close active file',keybindings:[monaco.KeyCode.Escape],
        keybindingContext:'editorTextFocus && !editorHasSelection && !editorHasMultipleSelections && !inSnippetMode && !suggestWidgetVisible && !findWidgetVisible && !parameterHintsVisible && !renameInputVisible && !editorHoverVisible && !inlineSuggestionVisible && !referenceSearchVisible',
        run:()=>{if(!collapseTree())return closeDocument(activeDoc)}
      });
      fmMonaco.onDidDispose(()=>{save.dispose();close.dispose()});
    }
    function fmEdit(file){
      if(!canAct())return;
      if(documents.has(file.hash))return activate(documents.get(file.hash));
      if(file.size>editorLimit)return fmToast(false,editorLimitMessage);
      const request=openingEditor={};
      const selector=document.activeElement?.matches('.fm-actions-menu')?'.fm-actions-menu':'.fm-file-name button';
      const path=itemPath(file);
      fmUpdateStatusbar();
      fmSetBusy('Opening '+file.name+'…');
      function finish(error){
        if(request!==openingEditor)return;
        openingEditor=null;
        fmUpdateStatusbar();
        if(error)fmToast(false,error);
      }
      fmApi({cmd:'get',target:file.hash},data=>{
        if(request!==openingEditor)return;
        if(typeof data.content!=='string'||typeof data.revision!=='string'||!data.revision)return finish('Cannot read this file.');
        if(new Blob([data.content]).size>editorLimit)return finish(editorLimitMessage);
        require(['vs/editor/editor.main'],()=>{
          if(request!==openingEditor)return;
          if(!fm.getClientRects().length||one('.pm-dialog[role]'))return finish();
          finish();
          if(!fmMonaco)createEditor();
          const model=monaco.editor.createModel(data.content,getLang(file.name));
          const tab=div('fm-tab');
          const doc={hash:file.hash,path,selector,model,tab,revision:data.revision,saved:model.getAlternativeVersionId()};
          documents.set(file.hash,doc);
          tab.innerHTML='<button type="button">'+icon(fileIcon(file))+'<span>'+fmEscape(file.name)+'</span></button>'+
            '<button type="button" aria-label="Close '+fmEscape(file.name)+'">'+icon('x')+'</button>';
          tab.firstElementChild.onclick=()=>activate(doc);
          tab.lastElementChild.onclick=()=>closeDocument(doc);
          tabStrip.append(tab);
          lucide.createIcons();
          activate(doc);
        },()=>finish('Editor unavailable. Check panel assets.'));
      },()=>finish());
    }

    byID('editor-save').onclick=function(){
      const doc=activeDoc;
      if(!doc||!editing||!canAct())return;
      const content=doc.model.getValue(monaco.editor.EndOfLinePreference.TextDefined,true);
      if(new Blob([content]).size>editorLimit){
        doc.message='Over 256 KiB · changes not saved';
        updateEditorStatus();
        return fmToast(false,editorLimitMessage);
      }
      // Capture the submitted version. Later keystrokes must remain dirty even on success.
      doc.model.pushStackElement(); // Undo must stop at the submitted text.
      const version=doc.model.getAlternativeVersionId();
      doc.failed=false;doc.message='Saving…';updateEditorStatus();
      function failed(message){
        doc.failed=true;
        doc.message='Save failed · '+(message||'Check the file before retrying.');
        updateEditorStatus();
      }
      fmApi({cmd:'put',target:doc.hash,content,revision:doc.revision},data=>{
        if(!Array.isArray(data.changed)||data.changed.length!==1||data.changed[0]?.hash!==doc.hash||
            !data.revision||typeof data.revision!=='string')return failed('Could not verify the saved file. Check it before retrying.');
        doc.revision=data.revision;doc.saved=version;
        doc.message=dirty(doc)?'':'Saved · Editor limit · 256 KiB';
        refreshAfterEdit=true;
        updateEditorStatus();
        fmToast(true,dirty(doc)?'Saved the earlier version. New changes are unsaved.':'Saved');
      },failed,{button:this,buttonText:'Saving...',busyText:'Saving file...',silentError:true});
    };
    function disposeDoc(doc){
      if(activeDoc===doc)activeDoc=null;
      documents.delete(doc.hash);
      doc.tab.remove();
      if(!activeDoc)fmMonaco.setModel(null);
      doc.model.dispose();
      if(!documents.size){
        fmMonaco.dispose();
        fmMonaco=null;
        editorBody.replaceChildren();
      }
    }
    async function discard(docs){
      if(!docs.some(dirty))return true;
      closing=true;
      fm.dataset.discarding='true';
      fmUpdateStatusbar();
      const prompt='Discard your unsaved changes?';
      try{
        return window.panel.ask?await window.panel.ask(prompt,{title:docs.length>1?'Close all open files?':'Close file?',cta:'Discard changes'}):window.confirm(prompt);
      }finally{closing=false;delete fm.dataset.discarding;fmUpdateStatusbar()}
    }
    async function closeDocument(doc){
      if(closing||writing||opening||openingEditor||fmUploadBusy)return;
      if(!doc)return showWorkspace(false);
      if(!await discard([doc])){
        if(!fm.getClientRects().length)document.dispatchEvent(new CustomEvent('platform-navigate',{detail:'file-manager'}));
        fmMonaco?.focus();
        return;
      }
      disposeDoc(doc);
      if(documents.size)activate(activeDoc||Array.from(documents.values()).at(-1));
      else showWorkspace(false,doc);
    }
    async function leaveWorkspace(){
      if(fm.getClientRects().length||closing)return;
      if(writing || !await discard(Array.from(documents.values()))){
        if(!fm.getClientRects().length)document.dispatchEvent(new CustomEvent('platform-navigate',{detail:'file-manager'}));
        if(editing)fmMonaco?.focus();
        return;
      }
      for(const doc of documents.values())disposeDoc(doc);
      showWorkspace(false);
    }
    byID('editor-close').onclick=()=>closeDocument(activeDoc);
    function command(id){
      if(!activeDoc)return;
      fmMonaco.focus();
      fmMonaco.getAction(id)?.run();
    }
    byID('line').onclick=()=>command('editor.action.gotoLine');
    byID('find').onclick=()=>command('editor.action.startFindReplaceAction');
    function options(){
      fmMonaco?.updateOptions({fontSize:settings.fontSize,wordWrap:settings.wordWrap,minimap:{enabled:settings.minimap}});
      byID('wrap').setAttribute('aria-pressed',String(settings.wordWrap==='on'));
      fmMonaco?.focus();
    }
    byID('wrap').onclick=()=>{settings.wordWrap=settings.wordWrap==='on'?'off':'on';options()};
    byID('options').onclick=e=>menu(e.currentTarget,'Editor options',[
      action('Larger text · '+settings.fontSize+' px','zoom-in',()=>{settings.fontSize++;options()},settings.fontSize>=24),
      action('Smaller text','zoom-out',()=>{settings.fontSize--;options()},settings.fontSize<=11),
      action('Word wrap',settings.wordWrap==='on'?'check':'wrap-text',()=>byID('wrap').click()),
      action('Minimap',settings.minimap?'check':'map',()=>{settings.minimap=!settings.minimap;options()}),
      action('Go to line','hash',()=>command('editor.action.gotoLine'),!activeDoc)
    ]);
    document.addEventListener('keydown',e=>{
      if(!editing || !workspaceKey(e))return;
      if(e.repeat){
        if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='s')e.preventDefault();
        return;
      }
      if(e.key==='Escape'){
        if(e.target.closest('.monaco-editor .find-widget,.monaco-editor .quick-input-widget'))return;
        e.preventDefault();
        if(!collapseTree())closeDocument(activeDoc);
      }else if(!e.altKey && !e.shiftKey && (e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='s'){
        e.preventDefault();byID('editor-save').click();
      }
    });

    one('#fm-modal').addEventListener('click', function(e) {
      if (e.target === this) fmHideModal();
    });
    one('#fm-upload-modal').addEventListener('click', function(e) {
      if (e.target === this) fmHideUploadModal();
    });

    function openFiles() {
      if (!fm.getClientRects().length) return;
      if (fm.dataset.started) {
        if(refreshAfterEdit && !editing && canAct())showWorkspace(false);
        return;
      }
      fm.dataset.started = 'yes';
      fmUpdateLocationPath();
      fmOpen('');
    }
    document.addEventListener('deploycp:files', openFiles);
    openFiles();
  }

});
