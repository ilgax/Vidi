(function () {
  'use strict';

  var app = document.getElementById('vidi-app');
  if (!app) return;
  var statusEl = document.querySelector('.status');
  var hintEl = document.querySelector('.hint');
  var errorEl = document.getElementById('error');
  var btn = document.getElementById('action');
  var token = app.dataset.repairToken;
  var base = window.location.pathname.replace(/fix-issue\/[^/]+$/, '');
  var running = false;

  function setChecking() {
    statusEl.textContent = 'Checking…';
    statusEl.className = 'status checking';
    hintEl.textContent = 'Checking the device health…';
    errorEl.textContent = '';
  }

  function render(data) {
    var status = data.status || 'error';
    statusEl.textContent = statusText(status);
    statusEl.className = 'status ' + (status === 'healthy' || status === 'repaired' ? 'healthy' : (status === 'repairing' || status === 'checking' ? 'checking' : 'problem'));
    hintEl.textContent = hintText(status, data.result || '');
    btn.textContent = actionText(status);
    btn.disabled = status === 'repairing' || status === 'checking';
  }

  function statusText(s) {
    if (s === 'healthy' || s === 'repaired') return 'Everything is working';
    if (s === 'repairing' || s === 'checking') return 'Checking…';
    if (s === 'manual_action_required') return 'Action needed';
    if (s === 'device_unreachable') return 'Device unreachable';
    if (s === 'management_removed') return 'Monitoring removed';
    return 'Issue detected';
  }

  function hintText(s) {
    if (s === 'manual_action_required') return 'Open Settings > General > VPN & Device Management > Vidi, then follow the shown action.';
    if (s === 'device_unreachable') return 'The device could not be reached. Try again in a few minutes.';
    if (s === 'management_removed') return 'Vidi monitoring was removed on this device. Ask your teacher for help.';
    if (s === 'error') return 'Something went wrong. Try again.';
    if (s === 'repaired') return 'All changes were applied.';
    return '';
  }

  function actionText(s) {
    if (s === 'healthy' || s === 'repaired') return 'Check Again';
    if (s === 'repairing' || s === 'checking') return 'Checking…';
    if (s === 'manual_action_required') return 'Show Instructions';
    return 'Fix Issue';
  }

  function responseData(res) {
    return res.json().then(function (body) { return body.data; }).catch(function () { return null; });
  }

  function poll(jobId) {
    fetch(base + 'fix-issue/api/jobs/' + encodeURIComponent(jobId), { headers: { 'X-Repair-Token': token } })
      .then(responseData)
      .then(function (data) {
        if (!data) { errorEl.textContent = 'Could not reach Vidi. Check your connection.'; running = false; return; }
        render(data);
        if (data.status === 'repairing' || data.status === 'checking') {
          setTimeout(function () { poll(jobId); }, 1500);
        } else {
          running = false;
        }
      })
      .catch(function () { errorEl.textContent = 'Could not reach Vidi. Check your connection.'; running = false; });
  }

  btn.addEventListener('click', function () {
    if (running) return;
    if (btn.textContent === 'Show Instructions') {
      hintEl.textContent = 'Open Settings > General > VPN & Device Management > Vidi, then follow the shown action.';
      return;
    }
    running = true;
    setChecking();
    fetch(base + 'fix-issue/api/jobs', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Repair-Token': token }
    })
      .then(responseData)
      .then(function (data) {
        if (!data || !data.id) { errorEl.textContent = 'Could not start a check.'; running = false; return; }
        render({ status: 'repairing' });
        poll(data.id);
      })
      .catch(function () { errorEl.textContent = 'Could not start a check.'; running = false; });
  });
}());
