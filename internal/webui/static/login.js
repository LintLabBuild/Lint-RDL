'use strict';
(function () {
  try {
    const a = localStorage.getItem('rdl.accent');
    if (a && /^#[0-9a-f]{6}$/i.test(a)) document.documentElement.style.setProperty('--accent', a);
  } catch (e) { /* storage blocked */ }

  async function signIn(body, form, err) {
    err.hidden = true;
    const btn = form.querySelector('button');
    btn.disabled = true;
    try {
      const res = await fetch('/login', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const out = await res.json().catch(() => ({}));
      if (res.ok) { location.replace('/'); return true; }
      err.textContent = out.message || ('Could not connect (' + res.status + ')');
      err.hidden = false;
    } catch (e) {
      err.textContent = 'Could not reach rdl. Is the service running?';
      err.hidden = false;
    } finally {
      btn.disabled = false;
    }
    return false;
  }

  const login = document.getElementById('login-form');
  const loginErr = document.getElementById('login-error');
  login.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    if (!(await signIn({ password: login.password.value }, login, loginErr))) login.password.select();
  });

  // A login link: the code is only used when the button is pressed (link
  // previews can't use it up), and it leaves the address bar at once.
  const code = new URLSearchParams(location.search).get('code');
  // The desktop window adds "#app": it made the link itself on this PC, so
  // there is nothing to confirm. A link preview runs no script.
  const fromApp = location.hash === '#app';
  if (code) {
    history.replaceState(null, '', '/login');
    const cf = document.getElementById('code-form');
    cf.hidden = false;
    login.hidden = true;
    cf.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      if (!(await signIn({ code }, cf, document.getElementById('code-error')))) {
        cf.querySelector('button').hidden = true;
        login.hidden = false;
      }
    });
    if (fromApp) cf.requestSubmit();
    else document.getElementById('code-btn').focus();
  }
})();
