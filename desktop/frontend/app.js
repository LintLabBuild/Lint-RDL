// Asks the Go side for a one-time sign-in link, then opens the web UI here.
const msg = document.getElementById('msg');
const retry = document.getElementById('retry');
async function go() {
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
retry.addEventListener('click', () => { document.querySelector('.spin').style.display = ''; go(); });
go();
