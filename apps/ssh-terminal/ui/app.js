(function () {
  'use strict';

  // 应用 manifest id；Host Bridge 消息携带 appId 便于宿主在多窗口时定位。
  var APP_ID = 'com.example.ssh-terminal';

  function byId(id) {
    return document.getElementById(id);
  }

  var modeEl = byId('mode');
  var hostEl = byId('host');
  var portEl = byId('port');
  var usernameEl = byId('username');
  var authMethodEl = byId('auth-method');
  var passwordFieldEl = byId('password-field');
  var passwordEl = byId('password');
  var keyFieldsEl = byId('key-fields');
  var privateKeyEl = byId('private-key');
  var passphraseEl = byId('passphrase');
  var connectForm = byId('connect-form');
  var connectBtn = byId('connect-btn');
  var disconnectBtn = byId('disconnect-btn');
  var statusEl = byId('status');
  var userInfoEl = byId('user-info');
  var hostkeyPanel = byId('hostkey-panel');
  var hostkeyTargetEl = byId('hostkey-target');
  var hostkeyFingerprintEl = byId('hostkey-fingerprint');
  var hostkeyAlgorithmEl = byId('hostkey-algorithm');
  var hostkeyAcceptBtn = byId('hostkey-accept');
  var hostkeyRejectBtn = byId('hostkey-reject');

  var term = null;
  var fitAddon = null;
  var ws = null;
  var connected = false;
  var connecting = false;
  var pendingChallenge = null;

  // Host Bridge：发送顶层字段消息（v:1 + type + appId），仅在 iframe 中通知父窗口。
  function hostSend(type, fields) {
    if (!window.parent || window.parent === window) {
      return;
    }
    var msg = { type: type, v: 1, appId: APP_ID };
    if (fields) {
      Object.keys(fields).forEach(function (key) {
        msg[key] = fields[key];
      });
    }
    window.parent.postMessage(msg, '*');
  }

  window.addEventListener('message', function (event) {
    var data = event.data;
    if (!data || data.v !== 1 || typeof data.type !== 'string') {
      return;
    }
    if (data.type === 'ffos:context') {
      var user = data.user || {};
      var label = '独立页面';
      if (user.name) {
        label = '用户: ' + user.name + (user.role ? ' (' + user.role + ')' : '');
      }
      userInfoEl.textContent = label;
    }
  });

  function setStatus(text, kind) {
    statusEl.textContent = text;
    statusEl.className = kind || '';
  }

  function setUiBusy(busy) {
    connectBtn.disabled = busy;
    disconnectBtn.disabled = !busy;
  }

  function syncAuthFields() {
    var useKey = authMethodEl.value === 'privateKey';
    passwordFieldEl.hidden = useKey;
    keyFieldsEl.hidden = !useKey;
  }

  function hideHostKeyPanel() {
    pendingChallenge = null;
    hostkeyPanel.hidden = true;
    hostkeyFingerprintEl.textContent = '';
    hostkeyTargetEl.textContent = '';
    hostkeyAlgorithmEl.textContent = '';
  }

  function showHostKeyPanel(msg) {
    pendingChallenge = msg;
    hostkeyTargetEl.textContent = (msg.host || '') + ':' + (msg.port || '');
    hostkeyFingerprintEl.textContent = msg.fingerprint || '';
    hostkeyAlgorithmEl.textContent = msg.algorithm || '';
    hostkeyPanel.hidden = false;
    setStatus('首次连接该主机，请确认主机密钥指纹后继续', 'warn');
    hostSend('ffos:notify', { text: 'SSH 主机密钥待确认：' + (msg.host || '') + ':' + (msg.port || '') });
  }

  // 计算 WebSocket 地址：从当前 iframe 路径推导子路径前缀，兼容 /apps/<id>/ 与被网关重写的根路径。
  function wsURL() {
    var pathname = window.location.pathname || '/';
    var base = pathname;
    if (base.charAt(base.length - 1) !== '/') {
      var idx = base.lastIndexOf('/');
      base = idx >= 0 ? base.substring(0, idx + 1) : '/';
    }
    var scheme = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    return scheme + '//' + window.location.host + base + 'ws';
  }

  function wsSend(msg) {
    if (!ws || ws.readyState !== 1) {
      return false;
    }
    ws.send(JSON.stringify(msg));
    return true;
  }

  function sendConnect() {
    var target = {
      mode: modeEl.value,
      host: hostEl.value.trim(),
      port: parseInt(portEl.value, 10) || 0,
      username: usernameEl.value.trim(),
    };
    var auth;
    if (authMethodEl.value === 'privateKey') {
      auth = {
        method: 'privateKey',
        privateKey: privateKeyEl.value,
        passphrase: passphraseEl.value,
      };
    } else {
      auth = { method: 'password', password: passwordEl.value };
    }
    var cols = term ? term.cols : 80;
    var rows = term ? term.rows : 24;
    // 凭据发送后立即清空表单内存中的明文，避免停留在页面 DOM 中。
    passwordEl.value = '';
    passphraseEl.value = '';
    privateKeyEl.value = '';
    hideHostKeyPanel();
    setStatus('正在连接 ' + target.username + '@' + target.host + ':' + target.port + '…', '');
    connecting = true;
    setUiBusy(true);
    wsSend({ type: 'connect', v: 1, target: target, auth: auth, cols: cols, rows: rows });
  }

  function openSocket(onOpen) {
    if (ws && (ws.readyState === 0 || ws.readyState === 1)) {
      if (ws.readyState === 1) {
        onOpen();
      } else {
        ws.addEventListener('open', onOpen, { once: true });
      }
      return;
    }
    var sock;
    try {
      sock = new WebSocket(wsURL());
    } catch (err) {
      setStatus('无法建立 WebSocket 连接', 'error');
      connecting = false;
      setUiBusy(false);
      return;
    }
    ws = sock;
    sock.onopen = function () {
      if (ws !== sock) {
        return;
      }
      onOpen();
    };
    sock.onmessage = function (event) {
      if (ws !== sock) {
        return;
      }
      var msg;
      try {
        msg = JSON.parse(event.data);
      } catch (err) {
        return;
      }
      if (!msg || msg.v !== 1) {
        return;
      }
      handleServerMessage(msg);
    };
    sock.onerror = function () {
      if (ws === sock) {
        setStatus('WebSocket 网络错误', 'error');
      }
    };
    sock.onclose = function () {
      if (ws !== sock) {
        return;
      }
      ws = null;
      connected = false;
      connecting = false;
      setUiBusy(false);
      hideHostKeyPanel();
      setStatus('连接已关闭', '');
    };
  }

  function handleServerMessage(msg) {
    switch (msg.type) {
      case 'hostkey-challenge':
        showHostKeyPanel(msg);
        break;
      case 'ready':
        connected = true;
        connecting = false;
        setUiBusy(true);
        hideHostKeyPanel();
        setStatus('已连接 ' + msg.username + '@' + msg.host + ':' + msg.port, 'ok');
        hostSend('ffos:window.setTitle', { title: 'SSH: ' + msg.username + '@' + msg.host });
        hostSend('ffos:notify', { text: 'SSH 已连接：' + msg.username + '@' + msg.host + ':' + msg.port });
        if (fitAddon) {
          try {
            fitAddon.fit();
          } catch (err) {
            // 忽略容器不可见时的 fit 错误
          }
        }
        break;
      case 'output':
        if (term) {
          term.write(msg.data || '');
        }
        break;
      case 'error':
        setStatus('错误 [' + (msg.code || '') + ']：' + (msg.message || ''), 'error');
        if (msg.code === 'SSH_HOST_KEY_CHANGED' || msg.code === 'SSH_HOST_KEY_REJECTED') {
          hideHostKeyPanel();
        }
        hostSend('ffos:notify', { text: 'SSH 错误：' + (msg.code || '') });
        break;
      case 'closed': {
        connected = false;
        connecting = false;
        setUiBusy(false);
        hideHostKeyPanel();
        setStatus('连接已断开（' + (msg.reason || 'closed') + '）', '');
        hostSend('ffos:notify', { text: 'SSH 已断开：' + (msg.reason || 'closed') });
        break;
      }
      default:
        break;
    }
  }

  function initTerminal() {
    if (!window.Terminal) {
      setStatus('xterm.js 资源未加载', 'error');
      return;
    }
    term = new window.Terminal({
      cursorBlink: true,
      convertEol: false,
      fontSize: 14,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      theme: {
        background: '#0b1220',
        foreground: '#e2e8f0',
        cursor: '#93c5fd',
        selectionBackground: '#334155',
      },
    });
    if (window.FitAddon && window.FitAddon.FitAddon) {
      fitAddon = new window.FitAddon.FitAddon();
      try {
        term.loadAddon(fitAddon);
      } catch (err) {
        fitAddon = null;
      }
    }
    term.open(byId('terminal'));
    if (fitAddon) {
      try {
        fitAddon.fit();
      } catch (err) {
        // 忽略初始布局异常
      }
    }
    term.onData(function (data) {
      if (connected) {
        wsSend({ type: 'input', v: 1, data: data });
      }
    });
    term.onResize(function (size) {
      if (connected) {
        wsSend({ type: 'resize', v: 1, cols: size.cols, rows: size.rows });
      }
    });
  }

  function refit() {
    if (!fitAddon) {
      return;
    }
    try {
      fitAddon.fit();
    } catch (err) {
      // 忽略不可见时的 fit 错误
    }
  }

  connectForm.addEventListener('submit', function (event) {
    event.preventDefault();
    if (connecting || connected) {
      return;
    }
    openSocket(sendConnect);
  });

  disconnectBtn.addEventListener('click', function () {
    if (!ws) {
      return;
    }
    setStatus('正在断开…', '');
    wsSend({ type: 'disconnect', v: 1 });
  });

  authMethodEl.addEventListener('change', syncAuthFields);
  modeEl.addEventListener('change', function () {
    if (modeEl.value === 'local' && !hostEl.value.trim()) {
      hostEl.value = '127.0.0.1';
    }
  });
  hostkeyAcceptBtn.addEventListener('click', function () {
    if (!pendingChallenge) {
      return;
    }
    var fingerprint = pendingChallenge.fingerprint;
    hideHostKeyPanel();
    wsSend({ type: 'hostkey-confirm', v: 1, fingerprint: fingerprint, accept: true });
    setStatus('已接受主机密钥，正在继续连接…', '');
  });
  hostkeyRejectBtn.addEventListener('click', function () {
    if (!pendingChallenge) {
      return;
    }
    var fingerprint = pendingChallenge.fingerprint;
    hideHostKeyPanel();
    wsSend({ type: 'hostkey-confirm', v: 1, fingerprint: fingerprint, accept: false });
    setStatus('已拒绝主机密钥', 'error');
  });

  var resizeTimer = null;
  window.addEventListener('resize', function () {
    if (resizeTimer) {
      window.clearTimeout(resizeTimer);
    }
    resizeTimer = window.setTimeout(refit, 80);
  });

  // 页面独立渲染：不等待宿主 context；主动向宿主请求上下文。
  syncAuthFields();
  initTerminal();
  hostSend('ffos:context', {});
})();
