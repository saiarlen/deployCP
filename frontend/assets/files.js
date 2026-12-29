document.addEventListener('DOMContentLoaded', () => {
  const one = selector => document.querySelector(selector);
  function div(className) {
    const el = document.createElement('div');
    el.className = className;
    return el;
  }
  function copyNotify(ok,msg){window.panel.tell({kind:ok?'success':'error',title:String(msg)});}
  var fm = one('#fm');
  if (fm) {
    var fmUrl = fm.dataset.url;
    var fmCsrf = fm.dataset.csrf;
    var fmRootPath = fm.dataset.rootPath || '/';
    var fmCwd = '';
    var fmCwdParent = '';
    var fmCwdPath = '/';
    var fmRootHash = '';
    var fmSelected = null;
    var fmSelectedMap = {};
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
        var result = { rm: 'removed', chmod: 'changed', mkdir: 'added', mkfile: 'added', rename: 'added', paste: 'added', archive: 'added', extract: 'added' }[params.cmd];
        var error = data && data.error;
        if (!error && result && (!data || !Array.isArray(data[result]) || !data[result].length)) {
          error = 'Could not verify the operation. Refresh the folder.';
        }
        if (error) {
          if (!(options && options.silentError)) fmToast(false, error);
          if (onErr) onErr(error, data);
          return;
        }
        if (cb) cb(data || {});
      }).catch(function(xhr) {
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
      if (!bytes || bytes <= 0) return '—';
      var u = ['B','KB','MB','GB'];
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
      fmSelectedMap = {};
      fmSelectedOrder = [];
      (files || []).forEach(function(file) {
        if (!file || !file.hash || file.volumeid) return;
        if (fmSelectedMap[file.hash]) return;
        fmSelectedMap[file.hash] = file;
        fmSelectedOrder.push(file.hash);
      });
      fmSelected = fmSelectedOrder.length ? fmSelectedMap[fmSelectedOrder[fmSelectedOrder.length - 1]] : null;
      fmLastSelectedHash = fmSelected && fmSelected.hash ? fmSelected.hash : '';
      fmSyncSelectionUI();
    }

    function fmSelectedFiles() {
      return fmSelectedOrder.map(function(hash) { return fmSelectedMap[hash]; }).filter(Boolean);
    }

    function fmSelectedHashes() {
      return fmSelectedFiles().map(function(file) { return file.hash; });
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
      fmSelected = fmSelectedOrder.length ? fmSelectedMap[fmSelectedOrder[fmSelectedOrder.length - 1]] : null;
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
      fmSetSelectedFiles(fmVisibleFiles.slice(start, end + 1));
      fmLastSelectedHash = file.hash;
    }

    function fmSelectAllVisible() {
      fmSetSelectedFiles(fmVisibleFiles);
    }

    function fmClearSelection() {
      fmSetSelectedFiles([]);
    }

    function fmSyncSelectionUI() {
      document.querySelectorAll('.fm-file-row').forEach(row => {
        var file = row.file;
        row.classList.toggle('is-selected', !!(file && fmSelectedMap[file.hash]));
      });
      fmUpdateStatusbar(fmVisibleFiles.length);
    }

    function fmTargetsPayload(files) {
      return (files || []).map(function(file) { return file && file.hash; }).filter(Boolean);
    }

    function fmUpdateStatusbar(fileCount) {
      var parts = [];
      if (typeof fileCount === 'number') parts.push(fileCount + ' items');
      var selected = fmSelectedFiles();
      if (selected.length === 1) parts.push('Selected: ' + selected[0].name);
      if (selected.length > 1) parts.push(selected.length + ' selected');
      if (fmClipboard && fmClipboard.targets && fmClipboard.targets.length) {
        parts.push((fmClipboard.cut ? 'Cut' : 'Copied') + ': ' + fmClipboard.name);
      }
      one('#fm-statusbar').textContent = parts.join(' • ') || 'Ready';
      one('#fm-btn-back').classList.toggle('is-disabled', !fmCwdParent);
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
      if(selector!=='#fm-editor-overlay')document.dispatchEvent(new CustomEvent('platform-dialog',{detail:one(selector)}));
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
            '<input class="field" id="fm-perm-mode" name="mode" value="' + fmEscape(file.perms || '0755') + '" placeholder="0755" required>' +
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

    function fmConfirmDelete(files) {
      files = Array.isArray(files) ? files.filter(Boolean) : (files ? [files] : []);
      if (!files.length) return;
      var label = files.length === 1 ? files[0].name : files.length + ' selected items';
      fmShowModal({
        title: files.length > 1 ? 'Delete Selected Items' : 'Delete Item',
        subtitle: 'This permanently removes the selected file or folder.',
        confirmText: 'Delete',
        body: '<p class="fm-modal-help">Delete <span class="font-mono">' + fmEscape(label) + '</span>?</p>',
        onSubmit: function() {
          fmApi({ cmd: 'rm', 'targets[]': fmTargetsPayload(files) }, function() {
            fmHideModal();
            fmOpen(fmCwd);
            fmToast(true, files.length > 1 ? 'Items deleted' : 'Item deleted');
          }, function() {
            fmHideModal();
            fmOpen(fmCwd);
          }, { button: one('#fm-modal-confirm'), buttonText: 'Deleting...', busyText: 'Deleting item...' });
        }
      });
    }

    function fmSetClipboard(files, cut) {
      files = Array.isArray(files) ? files.filter(Boolean) : (files ? [files] : []);
      if (!files.length) return;
      fmClipboard = {
        targets: fmTargetsPayload(files),
        cut: !!cut,
        name: files.length === 1 ? (files[0].name || 'item') : files.length + ' items'
      };
      fmUpdateStatusbar();
      fmToast(true, (cut ? 'Cut ' : 'Copied ') + fmClipboard.name);
    }

    function fmPaste(dstHash) {
      if (!fmClipboard || !fmClipboard.targets || !fmClipboard.targets.length) return;
      var payload = { cmd: 'paste', dst: dstHash || fmCwd, cut: fmClipboard.cut ? '1' : '0' };
      payload['targets[]'] = fmClipboard.targets;
      fmApi(payload, function() {
        var wasCut = fmClipboard && fmClipboard.cut;
        if (wasCut) fmClipboard = null;
        fmOpen(dstHash || fmCwd);
        fmToast(true, wasCut ? 'Moved item' : 'Pasted item');
        fmUpdateStatusbar();
      }, function() { fmOpen(fmCwd); }, { busyText: 'Pasting selection...' });
    }

    function fmOpenUploadModal() {
      if (one('#fm-btn-upload').disabled) {
        fmToast(false, 'Wait for the folder to load before uploading.');
        return;
      }
      fmShowOverlay('#fm-upload-modal');
      fmRenderUploadQueue();
    }

    function fmHideUploadModal() {
      if (fmUploadBusy) return;
      fmHideOverlay('#fm-upload-modal');
      if (fmUploadQueue.some(function(item) { return item.status === 'Done'; })) fmOpen(fmCwd);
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
      list.replaceChildren();
      if (!fmUploadQueue.length) {
        list.insertAdjacentHTML('beforeend','<div class="fm-empty">No files selected yet.</div>');
        return;
      }
      fmUploadQueue.forEach(function(item, idx) {
        var row = div('fm-upload-item');
        var removeBtn = !fmUploadBusy ? '<button type="button" class="fm-file-action fm-upload-remove" data-index="' + idx + '"><i data-lucide="x"></i></button>' : '';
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
      item.overwrite = false;
      item.offset = 0;
      item.progress = 0;
      item.status = message || 'Upload failed';
      fmUploadBusy = false;
      fmSetButtonLoading(one('#fm-upload-start'), false);
      fmRenderUploadQueue();
      fmUpdateStatusbar(fmVisibleFiles.length);
      fmToast(false, item.status);
    }

    function fmUploadNext(index) {
      if (index >= fmUploadQueue.length) {
        fmUploadBusy = false;
        fmSetButtonLoading(one('#fm-upload-start'), false);
        var skipped = fmUploadQueue.filter(function(item) { return item.status === 'Skipped'; }).length;
        fmToast(true, skipped ? (fmUploadQueue.length - skipped) + ' uploaded, ' + skipped + ' skipped' : 'Upload completed');
        fmUpdateStatusbar(fmVisibleFiles.length);
        fmHideUploadModal();
        return;
      }
      var item = fmUploadQueue[index];
      if (item.status === 'Done' || item.status === 'Skipped') return fmUploadNext(index + 1);
      if (!item.offset) item.progress = 0;
      var partBytes = 768 * 1024;
      var chunk = fm.dataset.chunks === 'yes' && item.file.size > partBytes;
      var offset = item.offset || 0;
      if (!offset) {
        if (chunk) item.uploadId = Array.from(window.crypto.getRandomValues(new Uint8Array(16)), function(b) { return b.toString(16).padStart(2, '0'); }).join('');
      }
      var end = chunk ? Math.min(offset + partBytes, item.file.size) : item.file.size;
      item.status = 'Uploading';
      fmRenderUploadQueue();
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
              fmRenderUploadQueue();
            });
          }

      xhr.onload = async function() {
        const data = xhr.response;
        if (xhr.status < 200 || xhr.status >= 300 || !data) return fmUploadFailed(item, data?.error);
        if (chunk && end < item.file.size && data && data.next === end) {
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
          item.status = 'Skipped';
          item.progress = 0;
          return fmUploadNext(index + 1);
        }
        if (end < item.file.size || !data || data.error || !data.added || !data.added.length) {
          return fmUploadFailed(item, data && data.error);
        }
        item.progress = 100;
        item.status = 'Done';
        fmRenderUploadQueue();
        fmUploadNext(index + 1);
      };
      xhr.send(fd);
    }

    function fmUpdateLocationPath() {
      var fullPath = String(fmRootPath || '').replace(/\/$/, '');
      if (fmCwdPath && fmCwdPath !== '/') fullPath += fmCwdPath;
      const bar=one('#fm-location-path');
      bar.title=fullPath;
      bar.replaceChildren();
      const segments=[fmRootPath,...fmCwdPath.split('/').filter(Boolean)];
      segments.forEach((name,index)=>{
        if(index)bar.append(' / ');
        const part=document.createElement(index===segments.length-1?'span':'button');
        part.textContent=name;
        if(part.tagName==='BUTTON'){
          part.type='button';
          part.disabled=!fmRootHash&&index===0;
          part.dataset.depth=index;
          if(index===0)part.onclick=()=>fmOpen(fmRootHash);
          else part.disabled=true;
        }
        bar.append(part);
      });
      bar.scrollLeft=bar.scrollWidth;
    }

    var treeRequest = 0;
    function fmRenderTree() {
      var request = ++treeRequest;
      const sidebar = one('#fm-sidebar');
      sidebar.replaceChildren();
      var pathParts = fmCwdPath.replace(/^\/+|\/+$/g, '').split('/').filter(Boolean);
      var rootHash = fmRootHash || '';

      function appendItem(entry, depth, active) {
        var icon = entry.isRoot ? 'hard-drive' : fmSidebarIcon(entry.name);
        var item = div('fm-tree-item');
        item.style.paddingLeft = (9 + depth * 14) + 'px';
        item.innerHTML = '<span class="fm-tree-icon"><i data-lucide="' + icon + '"></i></span><span class="fm-tree-label">' + fmEscape(entry.name) + '</span>';
        if (active) item.classList.add('is-active');
        item.addEventListener('click', () => fmOpen(entry.hash));
        sidebar.append(item);
      }

      appendItem({ name: 'Root', hash: rootHash, isRoot: true }, 0, pathParts.length === 0);

      function loadLevel(targetHash, depth, remainingParts) {
        fmApi({ cmd: 'tree', target: targetHash }, function(data) {
          if (request !== treeRequest) return;
          var dirs = (data.tree || []).filter(function(f){ return f.mime === 'directory'; });
          dirs.sort(function(a, b) { return a.name.toLowerCase().localeCompare(b.name.toLowerCase()); });
          dirs.forEach(function(entry) {
            var onActiveBranch = remainingParts.length > 0 && entry.name === remainingParts[0];
            appendItem(entry, depth, onActiveBranch && remainingParts.length === 1);
            if (onActiveBranch) {
              const crumb=one('#fm-location-path [data-depth="'+depth+'"]');
              if(crumb){crumb.disabled=false;crumb.onclick=()=>fmOpen(entry.hash);}
              loadLevel(entry.hash, depth + 1, remainingParts.slice(1));
            }
          });
          if (typeof lucide !== 'undefined') lucide.createIcons();
        }, null, { silentError: true });
      }

      loadLevel(rootHash, 1, pathParts);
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

    function fmRenderFiles(files) {
      const list = one('#fm-filelist');
      list.replaceChildren();
      list.insertAdjacentHTML('beforeend','<div class="fm-filelist-head"><span>Name</span><span style="text-align:right">Size</span><span class="fm-file-owner">Owner / Group</span><span class="fm-file-perms">Perms</span><span class="fm-file-date">Modified</span><span></span></div>');
      if (!files || !files.length) {
        fmVisibleFiles = [];
        fmClearSelection();
        list.insertAdjacentHTML('beforeend','<div class="fm-empty">Empty folder</div>');
        fmUpdateStatusbar(0);
        return;
      }
      files.sort(function(a,b) {
        var ad = a.mime === 'directory' ? 0 : 1;
        var bd = b.mime === 'directory' ? 0 : 1;
        if (ad !== bd) return ad - bd;
        return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
      });
      fmVisibleFiles = files.filter(function(item){ return !item.volumeid; });
      files.forEach(function(f) {
        if (f.volumeid) return;
        var isDir = f.mime === 'directory';
        var icon = isDir ? '<i data-lucide="folder" class="fm-icon-folder"></i>' : '<i data-lucide="file"></i>';
        var row = div('fm-file-row');
        row.file = f;
        row.innerHTML = (
          '<div class="fm-file-name">' + icon + '<span>' + fmEscape(f.name) + '</span></div>' +
          '<div class="fm-file-size">' + (isDir ? '—' : fmFormatSize(f.size)) + '</div>' +
          '<div class="fm-file-owner">' + fmEscape((f.owner || '—') + ':' + (f.group || '—')) + '</div>' +
          '<div class="fm-file-perms">' + fmEscape(f.perms || '—') + '</div>' +
          '<div class="fm-file-date">' + fmFormatDate(f.ts) + '</div>' +
          '<div class="fm-file-actions">' +
            ((!isDir && fmIsText(f.name, f.mime)) ? '<button class="fm-file-action fm-action-edit" aria-label="Edit"><i data-lucide="pencil"></i></button>' : '') +
            (!isDir ? '<button class="fm-file-action fm-action-download" aria-label="Download"><i data-lucide="download"></i></button>' : '') +
            '<button class="fm-file-action fm-action-rename" aria-label="Rename"><i data-lucide="type"></i></button>' +
            '<button class="fm-file-action fm-action-delete" aria-label="Delete"><i data-lucide="trash-2"></i></button>' +
          '</div>'
        );
        row.addEventListener('dblclick', function() {
          var file = this.file;
          if (file.mime === 'directory') fmOpen(file.hash);
          else if (fmIsText(file.name, file.mime)) fmEdit(file);
          else window.open(fmUrl + '?cmd=file&target=' + encodeURIComponent(file.hash) + '&download=1', '_blank');
        });
        row.addEventListener('click', function(e) {
          if (e.target.closest('.fm-file-action')) return;
          var file = this.file;
          if (e.shiftKey) fmSelectRange(file);
          else if (e.metaKey || e.ctrlKey) fmToggleSelection(file);
          else fmSelectOnly(file);
        });
        row.addEventListener('contextmenu', function(e) {
          e.preventDefault();
          var file = this.file;
          if (!fmSelectedMap[file.hash]) fmSelectOnly(file);
          fmSelected = file;
          fmShowContext(e.clientX, e.clientY, file);
        });
        row.querySelector('.fm-action-edit')?.addEventListener('click', function() { fmEdit(row.file); });
        row.querySelector('.fm-action-download')?.addEventListener('click', function() { window.open(fmUrl + '?cmd=file&target=' + encodeURIComponent(row.file.hash) + '&download=1', '_blank'); });
        row.querySelector('.fm-action-rename').addEventListener('click', function() { fmStartRename(row); });
        row.querySelector('.fm-action-delete').addEventListener('click', function() { fmConfirmDelete(row.file); });
        list.append(row);
      });
      if (typeof lucide !== 'undefined') lucide.createIcons();
      fmSyncSelectionUI();
    }

    var folderRequest = 0;
    function fmOpen(hash) {
      var request = ++folderRequest;
      one('#fm-btn-upload').disabled = true;
      function folderFailed() {
        if (request === folderRequest) one('#fm-btn-upload').disabled = !fmCwd;
      }
      var params = { cmd: 'open' };
      if (!hash && !fmCwd) {
        params.init = '1';
        params.target = '';
      } else {
        params.target = hash || fmCwd;
      }
      fmApi(params, function(data) {
        if (request !== folderRequest) return;
        if (!data.cwd || !data.cwd.hash) {
          folderFailed();
          fmToast(false, 'Could not open the folder.');
          return;
        }
        fmCwd = data.cwd.hash;
        one('#fm-btn-upload').disabled = false;
        if (!fmRootHash && data.cwd && data.options && data.options.path === '/') {
          fmRootHash = data.cwd.hash;
        }
        fmCwdParent = data.cwd ? (data.cwd.phash || '') : '';
        fmCwdPath = data.options && data.options.path ? data.options.path : '/';
        fmClearSelection();
        fmUpdateLocationPath();
        fmRenderFiles(data.files || []);
        fmRenderTree();
        fmUpdateStatusbar((data.files || []).filter(function(item){ return !item.volumeid; }).length);
      }, folderFailed);
    }

    function fmPlaceContext(menu, x, y) {
      var gap = 8;
      var width = document.documentElement.clientWidth;
      var height = document.documentElement.clientHeight;
      Object.assign(menu.style, {
        left: 0, top: 0, minWidth: Math.min(220, width - 2 * gap) + 'px',
        maxWidth: width - 2 * gap + 'px', maxHeight: height - 2 * gap + 'px',
        overflow: 'auto', boxSizing: 'border-box'
      });
      document.body.append(menu);
      if (typeof lucide !== 'undefined') lucide.createIcons();
      var box = menu.getBoundingClientRect();
      Object.assign(menu.style, {
        left: Math.max(gap, Math.min(x, width - box.width - gap)) + 'px',
        top: Math.max(gap, Math.min(y, height - box.height - gap)) + 'px'
      });
    }

    function fmShowContext(x, y, file) {
      fmHideContext();
      var isDir = file && file.mime === 'directory';
      var selected = fmSelectedFiles();
      var hasSelection = selected.length > 0;
      var useSelection = file && selected.length > 1 && fmSelectedMap[file.hash];
      const menu = div('fm-context');
      menu.id = 'fm-context';
      function action(label, handler, disabled=false, danger=false) {
        const item = div('fm-context-item');
        item.innerHTML = label;
        item.classList.toggle('is-disabled',disabled);
        item.classList.toggle('fm-context-danger',danger);
        if (!disabled) item.addEventListener('click', handler);
        menu.append(item);
      }
      if (!file) {
        action('<i data-lucide="folder-plus"></i> New Folder', function(){ fmHideContext(); fmShowCreateModal('folder'); });
        action('<i data-lucide="file-plus"></i> New File', function(){ fmHideContext(); fmShowCreateModal('file'); });
        action('<i data-lucide="upload"></i> Upload', function(){ fmHideContext(); fmOpenUploadModal(); });
        action('<i data-lucide="list-checks"></i> Select All', function(){ if (!fmVisibleFiles.length) return; fmHideContext(); fmSelectAllVisible(); }, !fmVisibleFiles.length);
        action('<i data-lucide="clipboard-paste"></i> Paste', function(){ if (!fmClipboard) return; fmHideContext(); fmPaste(fmCwd); }, !fmClipboard);
      }
      if (useSelection) {
        action('<i data-lucide="copy"></i> Copy Selected', function(){ fmSetClipboard(selected, false); fmHideContext(); });
        action('<i data-lucide="scissors"></i> Cut Selected', function(){ fmSetClipboard(selected, true); fmHideContext(); });
        action('<i data-lucide="archive"></i> Compress Selected', function(){ fmHideContext(); fmShowCompressModal(selected); });
        action('<i data-lucide="clipboard-paste"></i> Paste Here', function(){ if (!fmClipboard) return; fmHideContext(); fmPaste(fmDestinationHash(file)); }, !fmClipboard);
        menu.append(div('fm-context-sep'));
        action('<i data-lucide="trash-2"></i> Delete Selected', function(){ fmHideContext(); fmConfirmDelete(selected); }, false, true);
        fmPlaceContext(menu, x, y);
        return;
      }
      if (isDir) {
        action('<i data-lucide="folder-open"></i> Open', function(){ fmHideContext(); fmOpen(file.hash); });
      }
      if (file && !isDir && fmIsText(file.name, file.mime)) {
        action('<i data-lucide="pencil"></i> Edit', function(){ fmHideContext(); fmEdit(file); });
      }
      if (file && !isDir) {
        action('<i data-lucide="download"></i> Download', function(){ fmHideContext(); window.open(fmUrl + '?cmd=file&target=' + encodeURIComponent(file.hash) + '&download=1', '_blank'); });
      }
      if (file) {
        action('<i data-lucide="copy"></i> Copy', function(){ fmSetClipboard(file, false); fmHideContext(); });
        action('<i data-lucide="scissors"></i> Cut', function(){ fmSetClipboard(file, true); fmHideContext(); });
        action('<i data-lucide="clipboard-paste"></i> Paste Here', function(){ if (!fmClipboard) return; fmHideContext(); fmPaste(fmDestinationHash(file)); }, !fmClipboard);
        action('<i data-lucide="type"></i> Rename', function(){ fmHideContext(); var row = Array.from(document.querySelectorAll('.fm-file-row')).find(row => row.file.hash === file.hash); fmStartRename(row); });
        action('<i data-lucide="shield"></i> Change Permissions', function(){ fmHideContext(); fmShowPermissionsModal(file); });
        action('<i data-lucide="archive"></i> Compress', function(){ fmHideContext(); fmShowCompressModal(file); });
        if (fmIsArchive(file)) {
          action('<i data-lucide="package-open"></i> Extract', function(){ fmHideContext(); fmExtractArchive(file); });
        }
        menu.append(div('fm-context-sep'));
        action('<i data-lucide="trash-2"></i> Delete', function(){ fmHideContext(); fmConfirmDelete(file); }, false, true);
      } else if (hasSelection) {
        action('<i data-lucide="copy"></i> Copy Selected', function(){ fmSetClipboard(selected, false); fmHideContext(); });
        action('<i data-lucide="scissors"></i> Cut Selected', function(){ fmSetClipboard(selected, true); fmHideContext(); });
        menu.append(div('fm-context-sep'));
        action('<i data-lucide="trash-2"></i> Delete Selected', function(){ fmHideContext(); fmConfirmDelete(selected); }, false, true);
      }
      fmPlaceContext(menu, x, y);
    }

    function fmHideContext() { one('#fm-context')?.remove(); }
    document.addEventListener('click', fmHideContext);
    fm.addEventListener('contextmenu', function(e) {
      if (e.target.closest('.fm-file-row')) return;
      e.preventDefault();
      fmShowContext(e.clientX, e.clientY, null);
      fmUpdateStatusbar();
    });

    function fmStartRename(row) {
      var file = row.file;
      var name = row.querySelector('.fm-file-name span');
      var old = file.name;
      const input = document.createElement('input');
      input.className='fm-rename-input';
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
      });
    }

    one('#fm-btn-newfolder').addEventListener('click', function() { fmShowCreateModal('folder'); });
    one('#fm-btn-newfile').addEventListener('click', function() { fmShowCreateModal('file'); });
    one('#fm-btn-select-all').addEventListener('click', function() {
      if (!fmVisibleFiles.length) return;
      if (fmSelectedFiles().length === fmVisibleFiles.length) fmClearSelection();
      else fmSelectAllVisible();
    });
    one('#fm-btn-refresh').addEventListener('click', function() {
      var btn = this;
      fmSetButtonLoading(btn, true, 'Refreshing...');
      fmSetBusy('Refreshing folder...');
      fmOpen(fmCwd);
      setTimeout(function() {
        fmSetButtonLoading(btn, false);
        fmUpdateStatusbar();
      }, 250);
    });
    one('#fm-btn-back').addEventListener('click', function() { if (fmCwdParent) fmOpen(fmCwdParent); });

    for (const event of 'mousedown focusin'.split(' ')) fm.addEventListener(event, function() {
      fmKeyboardActive = true;
    });
    for (const event of 'mousedown focusin'.split(' ')) document.addEventListener(event, function(e) {
      if (!e.target.closest('#fm, #fm-modal, #fm-upload-modal, #fm-editor-overlay')) fmKeyboardActive = false;
    });
    document.addEventListener('keydown', function(e) {
      var target = e.target;
      if (!fmKeyboardActive && !target.closest('#fm')) return;
      if (target.matches('input, textarea, select') || target.closest('.monaco-editor')) return;
      if ((e.ctrlKey || e.metaKey) && String(e.key || '').toLowerCase() === 'a') {
        e.preventDefault();
        fmSelectAllVisible();
      }
      if (e.key === 'Escape') {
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
      fmSetButtonLoading(this, true, 'Uploading...');
      fmSetBusy('Uploading files...');
      fmUploadNext(0);
    });
    one('#fm-upload-dropzone').addEventListener('click', function() { one('#fm-upload-input').click(); });
    for (const event of 'dragenter dragover'.split(' ')) one('#fm-upload-dropzone').addEventListener(event, function(e) {
      e.preventDefault();
      e.stopPropagation();
      this.classList.add('is-dragover');
    });
    for (const event of 'dragleave dragend drop'.split(' ')) one('#fm-upload-dropzone').addEventListener(event, function(e) {
      e.preventDefault();
      e.stopPropagation();
      this.classList.remove('is-dragover');
      if (e.type === 'drop' && e && e.dataTransfer && e.dataTransfer.files) {
        fmQueueFiles(e.dataTransfer.files);
      }
    });

    var editorLimit = 256 * 1024;
    var editorLimitMessage = 'The editor supports up to 256 KiB. Download larger files and upload your changes.';
    var savedVersion, openingEditor = false;
    function hasEdits() {
      return fmMonaco && fmMonaco.getModel().getAlternativeVersionId() !== savedVersion;
    }
    function updateEditorStatus() {
      one('#fm-editor-status').textContent = hasEdits() ? 'Unsaved changes' : 'Editor limit · 256 KiB';
    }
    window.addEventListener('beforeunload', function(event) {
      if (!hasEdits()) return;
      event.preventDefault();
      event.returnValue = '';
    });

    function fmEdit(file) {
      if (openingEditor || one('#fm-editor-overlay').getClientRects().length) return;
      if (file.size > editorLimit) { fmToast(false, editorLimitMessage); return; }
      openingEditor = true;
      fmApi({ cmd: 'get', target: file.hash }, function(data) {
        openingEditor = false;
        if (typeof data.content !== 'string' || !data.revision) { fmToast(false, 'Cannot read this file.'); return; }
        var revision = data.revision;
        one('#fm-editor-title').textContent = file.name;
        one('#fm-editor-status').textContent = 'Loading editor…';
        one('#fm-editor-subtitle').textContent = fmRootPath.replace(/\/$/, '') + (fmCwdPath === '/' ? '' : fmCwdPath) + '/' + file.name;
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
            fontFamily: "'JetBrains Mono','Fira Code',Consolas,monospace",
            minimap: { enabled: window.innerWidth > 900 },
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
            if (!data.changed || !data.changed.length || !data.revision) { saveFailed(); return; }
            revision = data.revision;
            savedVersion = version;
            updateEditorStatus();
            fmToast(true, 'Saved');
            fmOpen(fmCwd);
          }, saveFailed, { button: this, buttonText: 'Saving...', busyText: 'Saving file...', silentError: true });
          function saveFailed(message) {
            one('#fm-editor-status').textContent = 'Save failed · ' + (message || 'Check the file before retrying.');
          }
        };
      }, function() { openingEditor = false; });
    }

    one('#fm-editor-close').addEventListener('click', fmCloseEditor);
    async function fmCloseEditor() {
      if (one('#fm-editor-save').disabled) return;
      const prompt='Discard your unsaved changes?';
      if (hasEdits() && !(window.panel.ask ? await window.panel.ask(prompt,{cta:'Discard changes'}) : window.confirm(prompt))) return;
      if (fmMonaco) { fmMonaco.dispose(); fmMonaco = null; }
      fmHideOverlay('#fm-editor-overlay');
      one('#fm-editor-body').replaceChildren();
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
