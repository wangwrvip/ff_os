(function () {
  'use strict';

  var output = document.getElementById('output');

  function send(type, payload) {
    if (window.parent && window.parent !== window) {
      window.parent.postMessage({ v: 1, type: type, payload: payload || {} }, '*');
    }
  }

  function show(value) {
    if (output) {
      output.textContent = typeof value === 'string' ? value : JSON.stringify(value, null, 2);
    }
  }

  window.addEventListener('message', function (event) {
    var data = event.data;
    if (!data || data.v !== 1) {
      return;
    }
    if (data.type === 'osdir:context') {
      show(data.payload || {});
    } else if (data.type === 'osdir:error') {
      show('Host Bridge 错误: ' + JSON.stringify(data.payload || {}));
    }
  });

  document.getElementById('btn-title').addEventListener('click', function () {
    send('osdir:window.setTitle', { title: 'My App' });
  });
  document.getElementById('btn-notify').addEventListener('click', function () {
    send('osdir:notify', { title: 'Hello', body: '来自独立应用示例的通知' });
  });

  send('osdir:context', {});
  fetch('api/hello', { credentials: 'same-origin' })
    .then(function (resp) { return resp.json(); })
    .then(function (data) { show(data); })
    .catch(function (err) { show('API 请求失败: ' + err); });
})();
