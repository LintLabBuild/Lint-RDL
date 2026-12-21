// Asks the Go side for a one-time sign-in link, then opens the web UI here.
// Everything stays inside this function: Wails puts the Go methods on
// window.go, so a global named "go" would overwrite them.
(function () {
  const msg = document.getElementById('msg');
  const retry = document.getElementById('retry');
  async function connect() {
    retry.hidden = true;
    msg.textContent = 'Starting…';
    try {
      const url = await window.go.main.App.LoginURL();
      location.replace(url);
    } catch (e) {
      msg.textContent = String(e);
      document.querySelector('.spin').style.display = 'none';
      retry.hidden = false;
    }
  }
  retry.addEventListener('click', () => { document.querySelector('.spin').style.display = ''; connect(); });
  connect();
})();
