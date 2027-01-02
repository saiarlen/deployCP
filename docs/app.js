// Each guide remains readable without JavaScript.
const one = selector => document.querySelector(selector)
const many = selector => [...document.querySelectorAll(selector)]
const search = one('.search')
const modal = one('dialog')
const query = one('input[type=search]')
const results = one('#results')
const menu = one('.mobile')
const keywords = {
  'install': 'install server ubuntu debian almalinux vps profile',
  'platforms': 'website domain wordpress dns ssl lets encrypt php https',
  'runtimes': 'python go golang nodejs node.js php pm2 gunicorn systemd',
  'docker': 'compose container dockerfile rootless postgres mysql relay',
  'operations': 'file manager shortcuts editor nginx varnish redis logs database cron',
  'panel': 'sidebar preferences appearance timezone branding logo favicon users theme',
  'security': 'firewall ufw fail2ban ssh ftp ftps 2fa authenticator ip allowlist',
  'recovery': 'restore backup upgrade updates rollback',
  'troubleshooting': '502 503 403 404 errors verify-host logs',
  'community': 'collaborate contributing license sponsor github'
}
function showResults() {
  const words = query.value.toLowerCase().trim().split(/\s+/)
  const matches = guides.filter(([group, heading, path]) => {
    const text = (group+' '+heading+' '+path+' '+(!path.includes('#') ? keywords[path.split('.')[0]] : '')).toLowerCase()
    return words.every(word => text.includes(word))
  })
  const rank = row => words.every(word => row[1].toLowerCase().includes(word)) ? 0 : 1
  matches.sort((a,b) => rank(a) - rank(b))
  results.replaceChildren()
  if (!matches.length) results.textContent = 'No matches. Try a shorter search.'
  for (const [group, label, path] of matches) {
    const a = document.createElement('a')
    const small = document.createElement('small')
    small.textContent = group
    a.href = path
    a.append(small, label)
    a.onclick = () => modal.close()
    results.append(a)
  }
}
if (typeof guides !== 'undefined' && modal.showModal) {
  search.hidden = false
  search.onclick = () => {
    menu.open = false
    query.value = ''
    showResults()
    modal.showModal()
    query.focus()
  }
  query.oninput = showResults
  query.onkeydown = e => {
    if (e.key === 'Enter' || e.key === 'ArrowDown') {
      e.preventDefault()
      if (e.key === 'Enter') results.firstElementChild?.click()
      else results.firstElementChild?.focus()
    }
  }
  results.onkeydown = e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (e.key === 'ArrowDown') e.target.nextElementSibling?.focus()
      else (e.target.previousElementSibling || query).focus()
    }
  }
  document.addEventListener('keydown', e => {
    if (!modal.open && !/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) &&
      (e.key === '/' || ((e.ctrlKey || e.metaKey) && e.key === 'k'))) {
      e.preventDefault()
      search.click()
    }
    if (e.key === 'Escape' && menu.open) menu.open = false
  })
}
document.addEventListener('click', e => {
  if (!menu.contains(e.target)) menu.open = false
})
const screens = many('[data-screen]')
if (screens.length) {
  one('.switch').hidden = false
  for (const button of screens) button.onclick = () => {
    for (const b of screens) b.setAttribute('aria-pressed', String(b === button))
    const shot = one('.shot')
    shot.href = 'media/'+button.dataset.screen+'.png'
    shot.querySelector('img').src = shot.href
    shot.querySelector('img').alt = 'DeployCP '+button.textContent+' preview with sample data'
    shot.setAttribute('aria-label','Open full '+button.textContent+' screenshot')
  }
}
for (const block of many('.snippet')) {
  const button = document.createElement('button')
  const code = block.querySelector('code')
  const reset = () => button.textContent = 'Copy'
  reset()
  button.type = 'button'
  button.setAttribute('aria-live','polite')
  block.firstElementChild.append(button)
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(code.textContent)
      button.textContent = 'Copied'
    } catch {
      window.getSelection().selectAllChildren(code)
      button.textContent = 'Selected · copy manually'
    }
    setTimeout(reset,2200)
  }
}
const builder = one('.builder')
if (builder) {
  const profile = one('#profile')
  const access = one('#access')
  const components = one('.builder fieldset')
  const output = one('.builder code')
  const initial = output.textContent
  const hints = {
    minimal: 'Nginx, TLS tools, SQLite and host safeguards. Start here for a static site.',
    standard: 'Standard adds PHP-FPM and MariaDB. Choose this for WordPress.',
    full: 'Adds PostgreSQL, Redis, FTPS, Varnish and rootless Docker to Standard.',
    custom: 'Select the services your application requires.'
  }
  function update() {
    const name = profile.value
    components.hidden = name !== 'custom'
    const chosen = many('.builder input:checked').map(c => c.value)
    const valid = components.hidden || chosen.length > 0
    const options = []
    if (access.value === 'off') options.push('DEPLOYCP_PANEL_IP=off')
    if (!components.hidden) options.push('DEPLOYCP_COMPONENTS='+chosen.join(','))
    const block = builder.querySelector('.snippet')
    block.hidden = !valid
    block.querySelector('button').textContent = 'Copy'
    one('#profile-hint').textContent = valid ? hints[name] : 'Choose at least one service to generate the command.'
    output.textContent = valid ? initial.replace('--profile standard', '--profile '+name)
      .replace('sudo DEPLOYCP_VERSION', ['sudo', ...options, 'DEPLOYCP_VERSION'].join(' ')) : ''
  }
  one('.options').hidden = false
  builder.onchange = update
  update()
}
const sections = many('article h2')
if (sections.length) {
  const mark = () => {
    const head = sections.filter(h => h.getBoundingClientRect().top < 225).pop() || sections[0]
    for (const a of many('.toc a')) a.classList.toggle('current',a.hash === '#'+head.id)
  }
  document.addEventListener('scroll', mark, {passive:true})
  mark()
}
