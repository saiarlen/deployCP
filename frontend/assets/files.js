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
    var fmKeyboardActive = false;
    const editorTheme = () => document.body.classList.contains('light-theme') ? 'vs' : 'vs-dark';
    window.addEventListener('dc-theme', () => {
      if (fmMonaco) monaco.editor.setTheme(editorTheme());
    });

    require.config({ paths: { vs: '/assets/vendor/vs' } });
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
      return extLangs[n.split('.').pop()] || 'plaintext';
    }

    function fmToast(ok, msg) {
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
        if (!error && result && (!Array.isArray(data?.[result]) || data[result].length!==expected)) {
          error = 'Could not verify the operation. Refresh the folder.';
        }
        if (error) {
          if (!(options && options.silentError)) fmToast(false, error);
          if (onErr) onErr(error, data);
          return;
        }
        if (cb) cb(data || {});
      }).catch(function(xhr) {
        if (mutation) writing = false;
        const msg = xhr.notice ? xhr.message : 'File manager request failed. Refresh the folder to check its state.';
        if (!(options && options.silentError)) fmToast(false, msg);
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
      return d.toLocaleDateString() + ' ' + d.toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'});
    }

    function fmIsText(name, mime) {
      var lowerName = (name || '').toLowerCase();
      if (lowerName === '.env' || lowerName === '.gitignore' || lowerName === '.htaccess' || lowerName === '.npmrc' || lowerName === '.editorconfig') return true;
      if (lowerName === 'dockerfile' || lowerName === 'makefile') return true;
      if (mime && (mime.indexOf('text/') === 0 || mime === 'application/json' || mime === 'application/javascript' || mime === 'application/xml' || mime === 'application/x-httpd-php' || mime === 'application/x-sh')) return true;
      var ext = lowerName.indexOf('.') >= 0 ? lowerName.split('.').pop() : '';
      return !!extLangs[ext];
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
    const rows = byID('rows'), tree = byID('sidebar'), warning = byID('warning');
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
    const canAct = () => fmCwd && warning.hidden && !opening && !writing && !fmUploadBusy && !openingEditor;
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
      for (const button of fm.querySelectorAll('#fm-new,#fm-btn-upload,#fm-paste,[data-bulk],.fm-actions-menu')) button.disabled = disabled;
      byID('clipboard').hidden = !fmClipboard;
      if (fmClipboard) {
        const label = byID('clipboard').querySelector('span');
        label.title = label.textContent = (fmClipboard.cut?'Cut ':'Copied ')+fmClipboard.name+' → '+(fmCwdPath==='/'?'Root':fmCwdPath);
      }
      if (writing || fmUploadBusy) return;
      const count = fmVisibleFiles.length;
      const folders = fmVisibleFiles.filter(f=>f.mime==='directory').length;
      const bytes = fmVisibleFiles.reduce((n,f)=>n+(f.mime==='directory'?0:Number(f.size)||0),0);
      const total = search.value ? count+' of '+folderFiles.length : count;
      const summary = opening ? 'Opening folder…' : !fmCwd ? 'Folder unavailable' :
        total+' item'+((search.value?folderFiles.length:count)===1?'':'s')+' · '+folders+' folder'+(folders===1?'':'s')+
        ' · '+(count-folders)+' file'+(count-folders===1?'':'s')+' · '+fmFormatSize(bytes);
      if (byID('statusbar').textContent !== summary) byID('statusbar').textContent = summary;
    }

    function fmDestinationHash(file) {
      if (file && file.mime === 'directory') return file.hash;
      return fmCwd;
    }

    for(const button of fm.querySelectorAll('.fm-toolbar button[title]')){
      button.setAttribute('aria-label',button.title);
      button.removeAttribute('title');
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

    async function fmConfirmDelete(files) {
      if (!files.length || !canAct()) return;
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
      fmClipboard = {
        targets: fmTargetsPayload(files),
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
        if (!file) return;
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
        fmToast(true, skipped ? (fmUploadQueue.length - skipped) + ' uploaded, ' + skipped + ' skipped' : 'Upload completed');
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
      xhr.timeout = 900000;
      xhr.onerror = xhr.ontimeout = xhr.onabort = () => fmUploadFailed(item);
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
        if (xhr.status < 200 || xhr.status >= 300 || !data) return fmUploadFailed(item, data?.error);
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
          return fmUploadFailed(item, data && data.error);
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
      tree.replaceChildren();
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
            const dirs = (data.tree||[]).filter(f=>f.mime==='directory' && f.hash && f.hash!==entry.hash);
            dirs.sort(byName);
            if (!dirs.length) toggle.disabled = true;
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
      branch(tree,{name:'Root',hash:fmRootHash},0,true);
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
      fmVisibleFiles = folderFiles.filter(f=>f.name.toLowerCase().includes(query));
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
        empty.textContent = query?'No matching files or folders. Clear the search to see all items.':'This folder is empty. Upload files or create a new item.';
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
    });
    rows.addEventListener('dblclick',e=>{
      const row = e.target.closest('.fm-file-row');
      if (row && !e.target.closest('button,input,label,.fm-file-name')) openItem(row.file);
    });

    var folderRequest = 0;
    function fmOpen(hash,returnTo) {
      if (writing || fmUploadBusy || openingEditor) return;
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
          fmVisibleFiles = folderFiles = [];
          rows.replaceChildren();
          tree.replaceChildren();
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
        if (fmCwd !== data.cwd.hash) search.value = '';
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
        if (returnTo && document.activeElement===document.body) {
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
      const path = folderPath().replace(/\/$/,'')+'/'+file.name;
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
      if (e.target.closest('input,textarea')) return;
      e.preventDefault();
      showActions(e.target.closest('.fm-file-row'),e);
    });
    document.addEventListener('platform-section',()=>{
      fmKeyboardActive=false;
      if (openingEditor && !fm.getClientRects().length) {
        openingEditor=null;
        fmUpdateStatusbar();
      }
    });

    function fmStartRename(row) {
      var file = row.file;
      var name = row.querySelector('.fm-file-name button');
      if (!name || !canAct()) return;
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
      if (!tree.contains(e.target) && !e.target.closest('#fm-toggle-tree')) collapseTree();
    });
    byID('toggle-tree').onclick = e=>{
      tree.classList.toggle(fm.clientWidth<=700?'fm-tree-open':'fm-tree-toggle');
      e.currentTarget.setAttribute('aria-pressed',String(tree.getClientRects().length>0));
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
    byID('sort').onclick = e=>menu(e.currentTarget,'Sort files',Object.keys(sortLabels).map(key=>
      action(sortLabels[key],key!==sortBy?'arrow-down-up':direction===1?'arrow-up':'arrow-down',()=>sortFiles(key))));
    rows.addEventListener('keydown',e=>{
      const row = e.target.closest('.fm-file-row');
      if (!row || e.target.classList.contains('fm-rename-input')) return;
      if (e.key==='ArrowUp'||e.key==='ArrowDown') {
        e.preventDefault();
        const next = e.key==='ArrowUp'?row.previousElementSibling:row.nextElementSibling;
        next?.querySelector('.fm-file-name button')?.focus();
        if (next && e.shiftKey) {
          if (!fmLastSelectedHash) fmLastSelectedHash = row.file.hash;
          fmSelectRange(next.file);
        } else fmLastSelectedHash = '';
      } else if (e.key==='F2' && canAct()) {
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

    for (const event of 'mousedown focusin'.split(' ')) fm.addEventListener(event, function() {
      fmKeyboardActive = true;
    });
    for (const event of 'mousedown focusin'.split(' ')) document.addEventListener(event, function(e) {
      if (!e.target.closest('#fm, #fm-modal, #fm-upload-modal, #fm-editor-overlay')) fmKeyboardActive = false;
    });
    document.addEventListener('keydown', function(e) {
      var target = e.target;
      if (!fm.getClientRects().length || one('#fm-context') || one('.pm-dialog[role]')) return;
      if (!fmKeyboardActive && !target.closest('#fm')) return;
      if (target.matches('input:not([type=checkbox]), textarea, select') || target.closest('.monaco-editor')) return;
      if ((e.ctrlKey || e.metaKey) && String(e.key || '').toLowerCase() === 'a') {
        e.preventDefault();
        fmSelectAllVisible();
      }
      if (e.defaultPrevented) return;
      if (e.key === 'Escape') {
        if (collapseTree()) { e.preventDefault(); return; }
        if (fmSelectedOrder.length) e.preventDefault();
        fmClearSelection();
      }
    });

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
      if (!inQueue && one('.pm-dialog[role]')) return;
      if (inQueue) byID('upload-dropzone').classList.toggle('is-dragover',!drop);
      else fm.classList.toggle('fm-dragging',!drop);
      if (!drop) return;
      if (!canAct()) return fmToast(false,'Wait for the current operation to finish.');
      if (Array.from(event.dataTransfer.items).some(i=>i.webkitGetAsEntry?.()?.isDirectory)) {
        return fmToast(false,'Upload individual files or compress the folder first.');
      }
      if (!byID('upload-modal').getClientRects().length) fmOpenUploadModal();
      fmQueueFiles(event.dataTransfer.files);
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

    var editorLimit = 256 * 1024;
    var editorLimitMessage = 'The editor supports up to 256 KiB. Download larger files and upload your changes.';
    var savedVersion, openingEditor, refreshAfterEdit;
    function hasEdits() {
      return fmMonaco && fmMonaco.getModel().getAlternativeVersionId() !== savedVersion;
    }
    function updateEditorStatus() {
      one('#fm-editor-status').textContent = hasEdits() ? 'Unsaved changes' : 'Editor limit · 256 KiB';
    }
    window.addEventListener('beforeunload', function(event) {
      if (!hasEdits() && !fmUploadBusy && !writing) return;
      event.preventDefault();
      event.returnValue = '';
    });

    function fmEdit(file) {
      if (openingEditor || one('#fm-editor-overlay').getClientRects().length) return;
      if (file.size > editorLimit) { fmToast(false, editorLimitMessage); return; }
      const request = openingEditor = {};
      const trigger = document.activeElement;
      fmUpdateStatusbar();
      fmApi({ cmd: 'get', target: file.hash }, function(data) {
        if (request!==openingEditor) return;
        openingEditor = null;
        fmUpdateStatusbar();
        if (!fm.getClientRects().length || one('.pm-dialog[role]')) return;
        if (typeof data.content !== 'string' || typeof data.revision!=='string' || !data.revision) { fmToast(false, 'Cannot read this file.'); return; }
        if (trigger?.isConnected) trigger.focus({preventScroll:true});
        var revision = data.revision;
        one('#fm-editor-title').textContent = file.name;
        one('#fm-editor-status').textContent = 'Loading editor…';
        byID('editor-title').title = file.name;
        one('#fm-editor-subtitle').textContent = fmRootPath.replace(/\/$/, '') + (fmCwdPath === '/' ? '' : fmCwdPath) + '/' + file.name;
        byID('editor-subtitle').title = byID('editor-subtitle').textContent;
        fmShowOverlay('#fm-editor-overlay');
        const body = one('#fm-editor-body');
        body.replaceChildren();
        const editorBody = div('fm-editor-body');
        body.append(editorBody);
        require(['vs/editor/editor.main'], function() {
          if (!editorBody.isConnected) return;
          fmMonaco = monaco.editor.create(editorBody, {
            value: data.content || '',
            language: getLang(file.name),
            theme: editorTheme(),
            fontSize: 13,
            fontFamily: getComputedStyle(document.body).fontFamily,
            minimap: { enabled: window.innerWidth > 900 },
            lineNumbersMinChars: 3,
            folding: window.innerWidth > 600,
            glyphMargin: false,
            scrollBeyondLastLine: false,
            wordWrap: 'on',
            automaticLayout: true,
            tabSize: 2,
            renderWhitespace: 'selection',
            bracketPairColorization: { enabled: true },
            padding: { top: 10, bottom: 10 }
          });
          savedVersion = fmMonaco.getModel().getAlternativeVersionId();
          fmMonaco.onDidChangeModelContent(updateEditorStatus);
          fmMonaco.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS,()=>byID('editor-save').click());
          fmMonaco.focus();
          updateEditorStatus();
        }, function() {
          if (editorBody.isConnected) one('#fm-editor-status').textContent = 'Editor unavailable. Check panel assets.';
        });
        one('#fm-editor-save').onclick = function() {
          if (!fmMonaco) return;
          var content = fmMonaco.getModel().getValue(monaco.editor.EndOfLinePreference.TextDefined, true);
          if (new Blob([content]).size > editorLimit) {
            one('#fm-editor-status').textContent = 'Over 256 KiB · changes not saved';
            fmToast(false, editorLimitMessage);
            return;
          }
          var version = fmMonaco.getModel().getAlternativeVersionId();
          one('#fm-editor-status').textContent = 'Saving…';
          fmApi({ cmd: 'put', target: file.hash, content: content, revision: revision }, function(data) {
            if (!Array.isArray(data.changed) || !data.changed.length || typeof data.revision!=='string' || !data.revision) { saveFailed(); return; }
            revision = data.revision;
            savedVersion = version;
            updateEditorStatus();
            if (!hasEdits()) byID('editor-status').textContent = 'Saved · Editor limit · 256 KiB';
            fmToast(true, 'Saved');
            refreshAfterEdit = {hash:file.hash,selector:trigger.matches('.fm-actions-menu')?'.fm-actions-menu':'.fm-file-name button'};
          }, saveFailed, { button: this, buttonText: 'Saving...', busyText: 'Saving file...', silentError: true });
          function saveFailed(message) {
            one('#fm-editor-status').textContent = 'Save failed · ' + (message || 'Check the file before retrying.');
          }
        };
      }, function() { if (request===openingEditor) openingEditor = null; });
    }

    one('#fm-editor-close').addEventListener('click', fmCloseEditor);
    async function fmCloseEditor() {
      if (one('#fm-editor-save').disabled) return;
      const prompt='Discard your unsaved changes?';
      if (hasEdits() && !(window.panel.ask ? await window.panel.ask(prompt,{cta:'Discard changes'}) : window.confirm(prompt))) {
        if (!fm.getClientRects().length) document.dispatchEvent(new CustomEvent('platform-navigate',{detail:'file-manager'}));
        fmMonaco?.focus();
        return;
      }
      if (fmMonaco) {
        // Monaco 0.52 schedules a 50 ms word highlight on focus. Detach now,
        // then dispose after that task settles to avoid a rejected cancellation.
        const editor = fmMonaco;
        fmMonaco = null;
        setTimeout(()=>editor.dispose(),80);
      }
      fmHideOverlay('#fm-editor-overlay');
      one('#fm-editor-body').replaceChildren();
      byID('editor-save').onclick = null;
      if (refreshAfterEdit) {
        fmOpen(fmCwd,refreshAfterEdit);
        refreshAfterEdit = null;
      }
    }

    one('#fm-modal').addEventListener('click', function(e) {
      if (e.target === this) fmHideModal();
    });
    one('#fm-upload-modal').addEventListener('click', function(e) {
      if (e.target === this) fmHideUploadModal();
    });
    one('#fm-editor-overlay').addEventListener('click', function(e) {
      if (e.target === this) fmCloseEditor();
    });
    document.addEventListener('keydown', function(e) {
      if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('.pm-dialog[role], dialog[open]')) {
        if (one('#fm-editor-overlay').getClientRects().length) {
          // Finish the Escape event before mounting the discard alert.
          e.preventDefault();
          setTimeout(fmCloseEditor,0);
        }
        else if (one('#fm-modal').getClientRects().length) fmHideModal();
        else if (one('#fm-upload-modal').getClientRects().length) fmHideUploadModal();
      }
    });

    function openFiles() {
      if (!fm.getClientRects().length || fm.dataset.started) return;
      fm.dataset.started = 'yes';
      fmUpdateLocationPath();
      fmOpen('');
    }
    document.addEventListener('deploycp:files', openFiles);
    openFiles();
  }

});
