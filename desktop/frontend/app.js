// Asks the Go side for a one-time link, then opens the web UI here.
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
      // "#app" makes the page connect at once, with no button to press.
      location.replace(url + '#app');
    } catch (e) {
      msg.textContent = String(e);
      document.querySelector('.spin').style.display = 'none';
      retry.hidden = false;
    }
  }
  retry.addEventListener('click', () => { document.querySelector('.spin').style.display = ''; connect(); });
  connect();
})();
