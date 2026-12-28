// SPDX-License-Identifier: GPL-3.0-only
(() => {
  const form = document.getElementById('contact');
  const result = document.getElementById('result');
  const button = form.querySelector('button');
  const email = document.getElementById('email');
  const message = document.getElementById('message');
  // Retry an ambiguous response with the same key, without browser storage.
  let previous, key;
  button.disabled = false;
  form.addEventListener('submit', async event => {
    event.preventDefault();
    if (button.disabled) return;
    const body = JSON.stringify({email: email.value.trim(), message: message.value.trim()});
    if (body !== previous) {
      key = Array.from(crypto.getRandomValues(new Uint8Array(16)),
        n => ('0' + n.toString(16)).slice(-2)).join('');
      previous = body;
    }
    button.disabled = email.readOnly = message.readOnly = true;
    result.dataset.state = 'busy';
    result.textContent = result.dataset.busy;
    try {
      const response = await fetch(form.action, {
        method: 'POST', credentials: 'omit', redirect: 'error', cache: 'no-store',
        headers: {'Content-Type': 'application/json', 'Idempotency-Key': key}, body
      });
      if (response.status === 202) {
        const data = await response.json();
        if (data.status !== 'queued' || !/^[A-F0-9]{16}$/.test(data.reference)) throw Error();
        form.reset();
        form.hidden = true;
        previous = key = null;
        result.dataset.state = 'done';
        result.textContent = result.dataset.done + ' ' + data.reference;
        result.focus();
        return;
      }
      result.textContent = response.status === 429 ? result.dataset.limit :
        response.status === 400 ? result.dataset.invalid : result.dataset.error;
    } catch (_) {
      result.textContent = result.dataset.error;
    }
    result.dataset.state = 'error';
    button.disabled = email.readOnly = message.readOnly = false;
  });
})();
