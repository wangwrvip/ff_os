// 使用 Node 内置测试运行器与轻量 DOM/WebSocket 替身验证 SSH 终端前端脚本：
// 独立渲染、Host Bridge（context/setTitle/notify）、连接流程、主机密钥确认与终端输入输出。
// 运行：cd ui && node --test app_test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));

/** 创建模拟 DOM 元素：记录事件监听器与可直接读写的属性。 */
function makeElement(id, init = {}) {
  const listeners = {};
  return {
    id,
    hidden: false,
    disabled: false,
    value: '',
    textContent: '',
    className: '',
    ...init,
    addEventListener(type, fn) {
      (listeners[type] ||= []).push(fn);
    },
    dispatch(type, event = {}) {
      for (const fn of listeners[type] || []) fn(event);
    },
  };
}

/** 构造与 index.html 对应的模拟 DOM 与运行环境，加载并执行 ui/app.js。 */
function setupApp() {
  const elements = {
    mode: makeElement('mode', { value: 'local' }),
    host: makeElement('host', { value: '127.0.0.1' }),
    port: makeElement('port', { value: '22' }),
    username: makeElement('username', { value: 'root' }),
    'auth-method': makeElement('auth-method', { value: 'password' }),
    'password-field': makeElement('password-field'),
    password: makeElement('password', { value: 'secret-password' }),
    'key-fields': makeElement('key-fields', { hidden: true }),
    'private-key': makeElement('private-key'),
    passphrase: makeElement('passphrase'),
    'connect-form': makeElement('connect-form'),
    'connect-btn': makeElement('connect-btn'),
    'disconnect-btn': makeElement('disconnect-btn', { disabled: true }),
    status: makeElement('status'),
    'user-info': makeElement('user-info'),
    'hostkey-panel': makeElement('hostkey-panel', { hidden: true }),
    'hostkey-target': makeElement('hostkey-target'),
    'hostkey-fingerprint': makeElement('hostkey-fingerprint'),
    'hostkey-algorithm': makeElement('hostkey-algorithm'),
    'hostkey-accept': makeElement('hostkey-accept'),
    'hostkey-reject': makeElement('hostkey-reject'),
    terminal: makeElement('terminal'),
  };
  const document = {
    getElementById(id) {
      if (!elements[id]) throw new Error('missing element ' + id);
      return elements[id];
    },
  };

  const parentMessages = [];
  const parent = {
    postMessage(msg) {
      parentMessages.push(msg);
    },
  };
  const windowListeners = {};
  const location = {
    protocol: 'http:',
    host: 'ffos.example:8080',
    pathname: '/apps/com.example.ssh-terminal/',
  };
  const terminals = [];
  class MockTerminal {
    constructor(opts) {
      this.options = opts;
      this.cols = 100;
      this.rows = 30;
      this.writes = [];
      this.dataHandlers = [];
      this.resizeHandlers = [];
      this.opened = null;
      this.addon = null;
      terminals.push(this);
    }
    open(el) {
      this.opened = el;
    }
    loadAddon(addon) {
      this.addon = addon;
      addon.terminal = this;
    }
    fit() {
      this.cols = 120;
      this.rows = 40;
    }
    onData(fn) {
      this.dataHandlers.push(fn);
    }
    onResize(fn) {
      this.resizeHandlers.push(fn);
    }
    write(data) {
      this.writes.push(data);
    }
  }
  class MockFitAddon {
    fit() {
      if (this.terminal) this.terminal.fit();
    }
  }
  const sockets = [];
  class MockWebSocket {
    static OPEN = 1;
    static CONNECTING = 0;
    constructor(url) {
      this.url = url;
      this.readyState = MockWebSocket.CONNECTING;
      this.sent = [];
      sockets.push(this);
    }
    send(data) {
      this.sent.push(JSON.parse(data));
    }
  }

  const window = {
    parent,
    location,
    Terminal: MockTerminal,
    FitAddon: { FitAddon: MockFitAddon },
    addEventListener(type, fn) {
      (windowListeners[type] ||= []).push(fn);
    },
    setTimeout,
    clearTimeout,
  };
  const sandbox = {
    window,
    document,
    WebSocket: MockWebSocket,
    console,
    setTimeout,
    clearTimeout,
  };
  const code = fs.readFileSync(path.join(here, 'app.js'), 'utf8');
  vm.runInNewContext(code, sandbox, { filename: 'app.js' });
  return {
    elements,
    parentMessages,
    windowListeners,
    terminals,
    sockets,
    window,
    MockWebSocket,
    dispatchWindowMessage(data) {
      for (const fn of windowListeners.message || []) fn({ data });
    },
  };
}

test('独立渲染并发送 Host Bridge context（顶层字段）', () => {
  const env = setupApp();
  assert.equal(env.terminals.length, 1, '应初始化 xterm');
  assert.equal(env.elements['connect-btn'].disabled, false);
  assert.equal(env.elements['disconnect-btn'].disabled, true);
  assert.equal(env.parentMessages.length, 1);
  const ctx = env.parentMessages[0];
  assert.equal(ctx.type, 'ffos:context');
  assert.equal(ctx.v, 1);
  assert.equal(ctx.appId, 'com.example.ssh-terminal');
  assert.equal('payload' in ctx, false, 'Host Bridge 字段必须在顶层，不能包在 payload');
});

test('收到宿主 ffos:context 后展示用户信息', () => {
  const env = setupApp();
  env.dispatchWindowMessage({
    v: 1,
    type: 'ffos:context',
    appId: 'com.example.ssh-terminal',
    user: { name: 'admin', role: 'admin' },
  });
  assert.match(env.elements['user-info'].textContent, /admin/);
});

test('连接流程：WebSocket 子路径、主机密钥确认、ready/title/notify、输入输出与断开', () => {
  const env = setupApp();
  // 提交表单触发 WebSocket 连接。
  env.elements['connect-form'].dispatch('submit', { preventDefault() {} });
  assert.equal(env.sockets.length, 1);
  const ws = env.sockets[0];
  assert.equal(ws.url, 'ws://ffos.example:8080/apps/com.example.ssh-terminal/ws');
  ws.readyState = env.MockWebSocket.OPEN;
  ws.onopen();

  const connectMsg = ws.sent.find((m) => m.type === 'connect');
  assert.ok(connectMsg, '应发送 connect');
  assert.equal(connectMsg.v, 1);
  assert.deepEqual(connectMsg.target, {
    mode: 'local',
    host: '127.0.0.1',
    port: 22,
    username: 'root',
  });
  assert.deepEqual(connectMsg.auth, { method: 'password', password: 'secret-password' });
  assert.equal(env.elements.password.value, '', '发送后应清空密码输入框');

  // 主机密钥挑战 -> 显示面板 -> 接受。
  ws.onmessage({
    data: JSON.stringify({
      type: 'hostkey-challenge',
      v: 1,
      host: '127.0.0.1',
      port: 22,
      algorithm: 'ssh-ed25519',
      fingerprint: 'SHA256:test-fp',
      changed: false,
    }),
  });
  assert.equal(env.elements['hostkey-panel'].hidden, false);
  assert.equal(env.elements['hostkey-fingerprint'].textContent, 'SHA256:test-fp');
  env.elements['hostkey-accept'].dispatch('click');
  const confirmMsg = ws.sent.find((m) => m.type === 'hostkey-confirm');
  assert.deepEqual(
    { fingerprint: confirmMsg.fingerprint, accept: confirmMsg.accept, v: confirmMsg.v },
    { fingerprint: 'SHA256:test-fp', accept: true, v: 1 },
  );

  // ready -> 标题与通知（顶层字段），状态与按钮更新。
  ws.onmessage({
    data: JSON.stringify({
      type: 'ready',
      v: 1,
      sessionId: 's-1',
      host: '127.0.0.1',
      port: 22,
      username: 'root',
    }),
  });
  const titleMsg = env.parentMessages.find((m) => m.type === 'ffos:window.setTitle');
  assert.equal(titleMsg.title, 'SSH: root@127.0.0.1');
  assert.equal(titleMsg.v, 1);
  assert.equal(titleMsg.appId, 'com.example.ssh-terminal');
  const notifyConnect = env.parentMessages.find(
    (m) => m.type === 'ffos:notify' && m.text.includes('已连接'),
  );
  assert.ok(notifyConnect, '应发送连接通知');
  assert.equal(typeof notifyConnect.text, 'string');
  assert.equal(env.elements['disconnect-btn'].disabled, false);
  assert.match(env.elements.status.textContent, /已连接/);

  // 输出写入终端；终端输入/尺寸变化发回服务端。
  ws.onmessage({ data: JSON.stringify({ type: 'output', v: 1, data: 'hello from ssh' }) });
  assert.ok(env.terminals[0].writes.includes('hello from ssh'));
  env.terminals[0].dataHandlers[0]('ls\r');
  const inputMsg = ws.sent.find((m) => m.type === 'input');
  assert.equal(inputMsg.data, 'ls\r');
  env.terminals[0].resizeHandlers[0]({ cols: 132, rows: 43 });
  const resizeMsg = ws.sent.find((m) => m.type === 'resize');
  assert.equal(resizeMsg.cols, 132);
  assert.equal(resizeMsg.rows, 43);

  // 断开。
  env.elements['disconnect-btn'].dispatch('click');
  assert.ok(ws.sent.some((m) => m.type === 'disconnect' && m.v === 1));
  ws.onmessage({ data: JSON.stringify({ type: 'closed', v: 1, reason: 'client-disconnect' }) });
  assert.equal(env.elements['connect-btn'].disabled, false);
  assert.equal(env.elements['disconnect-btn'].disabled, true);
  assert.ok(
    env.parentMessages.some((m) => m.type === 'ffos:notify' && m.text.includes('已断开')),
    '应发送断开通知',
  );
});

test('拒绝主机密钥会发送 accept=false', () => {
  const env = setupApp();
  env.elements['connect-form'].dispatch('submit', { preventDefault() {} });
  const ws = env.sockets[0];
  ws.readyState = env.MockWebSocket.OPEN;
  ws.onopen();
  ws.onmessage({
    data: JSON.stringify({
      type: 'hostkey-challenge',
      v: 1,
      host: '127.0.0.1',
      port: 22,
      algorithm: 'ssh-ed25519',
      fingerprint: 'SHA256:x',
    }),
  });
  env.elements['hostkey-reject'].dispatch('click');
  const confirmMsg = ws.sent.find((m) => m.type === 'hostkey-confirm');
  assert.equal(confirmMsg.accept, false);
  assert.equal(env.elements['hostkey-panel'].hidden, true);
});
