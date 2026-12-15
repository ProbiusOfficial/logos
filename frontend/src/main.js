(function () {
  'use strict';

  /* ============================================================
   * 基础工具
   * ============================================================ */
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));
  const root = document.documentElement;

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }
  let toastTimer = null;
  function toast(msg) {
    const t = $('#toast');
    if (!t) return;
    t.textContent = String(msg == null ? '' : msg);
    t.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove('show'), 2400);
  }
  function copyText(text, msg) {
    text = String(text == null ? '' : text);
    const fallback = () => {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      let ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      ta.remove();
      toast(ok ? msg : '复制失败：剪贴板不可用');
    };
    const rt = window.runtime;
    if (rt && typeof rt.ClipboardSetText === 'function') {
      try {
        Promise.resolve(rt.ClipboardSetText(text)).then(() => toast(msg), fallback);
        return;
      } catch (e) { /* fall through */ }
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(() => toast(msg), fallback);
    } else {
      fallback();
    }
  }
  function fmtSize(n) {
    n = Number(n);
    if (!isFinite(n) || n < 0) return '—';
    if (n < 1024) return n + ' B';
    if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
    if (n < 1024 * 1024 * 1024) return (n / 1048576).toFixed(1) + ' MB';
    return (n / 1073741824).toFixed(2) + ' GB';
  }
  function fmtDur(ms) {
    ms = Number(ms) || 0;
    if (ms <= 0) return '';
    return ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(2) + 's';
  }
  function pad2(n) { return (n < 10 ? '0' : '') + n; }
  function fmtClock(ts) {
    const d = new Date(Number(ts) || Date.now());
    if (isNaN(d.getTime())) return '--:--:--';
    return pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }
  function hostOf(url) {
    const u = String(url || '').trim();
    if (!u) return '—';
    try { const x = new URL(u); return x.host || u; } catch (e) { /* ignore */ }
    const m = u.match(/^[a-z][a-z0-9+.-]*:\/\/([^\/?#]+)/i);
    if (m) return m[1];
    return u.split('/')[0] || u;
  }
  function normPath(p) {
    p = String(p == null ? '' : p).replace(/\\/g, '/');
    const abs = p.startsWith('/');
    const out = [];
    p.split('/').forEach(seg => {
      if (!seg || seg === '.') return;
      if (seg === '..') { if (out.length) out.pop(); return; }
      out.push(seg);
    });
    const s = (abs ? '/' : '') + out.join('/');
    return s || (abs ? '/' : '.');
  }
  function joinPath(cwd, name) {
    name = String(name == null ? '' : name);
    if (name.startsWith('/')) return normPath(name);
    cwd = String(cwd == null ? '' : cwd);
    if (!cwd || cwd === '.') return normPath(name);
    return normPath(cwd.replace(/\/+$/, '') + '/' + name);
  }
  function parentPath(p) {
    p = normPath(p || '/');
    if (p === '/' || p === '.') return '/';
    const i = p.lastIndexOf('/');
    if (i <= 0) return p.startsWith('/') ? '/' : '.';
    return p.slice(0, i);
  }
  function baseName(p) {
    p = String(p || '');
    const i = p.lastIndexOf('/');
    return i >= 0 ? p.slice(i + 1) : p;
  }
  function b64ToBytes(b64) {
    const bin = atob(String(b64 || '').replace(/\s+/g, ''));
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }
  function bytesToB64(bytes) {
    let s = '';
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
      s += String.fromCharCode.apply(null, bytes.subarray(i, i + chunk));
    }
    return btoa(s);
  }
  function utf8B64(str) { return bytesToB64(new TextEncoder().encode(String(str == null ? '' : str))); }
  function readFileB64(file) {
    return new Promise((resolve, reject) => {
      const fr = new FileReader();
      fr.onload = () => {
        const s = String(fr.result || '');
        const i = s.indexOf(',');
        resolve(i >= 0 ? s.slice(i + 1) : s);
      };
      fr.onerror = () => reject(new Error('读取本地文件失败'));
      fr.readAsDataURL(file);
    });
  }
  function downloadBlob(filename, data, type) {
    const blob = (data instanceof Blob) ? data : new Blob([data], { type: type || 'application/octet-stream' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = filename || 'download.bin';
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 1500);
  }
  function truncText(s, max) {
    s = String(s == null ? '' : s);
    max = max || 200000;
    if (s.length <= max) return s;
    return s.slice(0, max) + '\n…（输出过长，已截断，共 ' + s.length + ' 字符）';
  }

  /* ============================================================
   * RPC 适配器（Wails 桌面 / headless HTTP）
   * ============================================================ */
  function getBinding() {
    if (window.go) {
      if (window.go.api && window.go.api.Core) return window.go.api.Core;
      if (window.go.main && window.go.main.App) return window.go.main.App;
    }
    return null;
  }
  async function rpc(method, ...args) {
    const binding = getBinding();
    if (binding && typeof binding[method] === 'function') {
      try { return await binding[method](...args); }
      catch (e) { throw new Error((e && (e.message || e)) + ''); }
    }
    let res;
    try {
      res = await fetch('/api/invoke', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ method, args })
      });
    } catch (e) {
      throw new Error('后端无响应');
    }
    let payload;
    try { payload = await res.json(); } catch (e) { throw new Error('后端无响应'); }
    if (!payload) throw new Error('后端无响应');
    if (!payload.ok) throw new Error(payload.error || 'rpc failed');
    return payload.result;
  }

  /* ============================================================
   * 全局状态
   * ============================================================ */
  const EXT_MODULES = [
    { id: 'overview', name: '会话概况', desc: '会话信息与快捷操作', tag: '核心' },
    { id: 'caps', name: '能力与升级', desc: '能力与升级入口', tag: '核心' },
    { id: 'stable', name: '稳定 Shell', desc: '转为反向 / 正向稳定 Shell', tag: '' },
    { id: 'tty', name: '终端固化', desc: '检测与固化 TTY', tag: '' },
    { id: 'snippets', name: '快捷命令', desc: '命令速查与填入', tag: '', defaultOff: true },
    { id: 'tunnels', name: '隧道与回连', desc: '隧道状态与复制', tag: '' },
    { id: 'activity', name: '最近活动', desc: '最近审计记录', tag: '' }
  ];
  const EXT_ICON = {
    note: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4h14v16H5z"/><path d="M8.5 9h7M8.5 13h7M8.5 17h4"/></svg>',
    pulse: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12h4l2.5-6 4 12 2.5-6h5"/></svg>',
    folder: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"><path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v7.5a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2v-9.5Z"/></svg>',
    tunnel: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M7 17a7 7 0 0 1 0-10M17 7a7 7 0 0 1 0 10"/><circle cx="12" cy="12" r="2.2"/></svg>',
    rev: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg>',
    bolt: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"><path d="M13 2.5L5 13.5h6l-1 8 9-11.5h-6l1-7.5Z"/></svg>',
    layers: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"><path d="M12 3.5L3.5 8 12 12.5 20.5 8 12 3.5Z"/><path d="M3.5 12.5L12 17l8.5-4.5M3.5 17L12 21.5 20.5 17"/></svg>',
    check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>',
    edit: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3Z"/><path d="M13.5 6.5l3 3"/></svg>',
    copy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"><rect x="8" y="8" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h8"/></svg>',
    trash: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 7h15M9 7V4.8h6V7M7 7l.8 12h8.4L17 7"/></svg>',
    play: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"><path d="M8 5.5v13l10.5-6.5L8 5.5Z"/></svg>',
    up: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 19V5M6 11l6-6 6 6"/></svg>'
  };
  function extDefaultPanelConfig() {
    const enabled = {};
    EXT_MODULES.forEach(m => { enabled[m.id] = !m.defaultOff; });
    return { order: EXT_MODULES.map(m => m.id), enabled };
  }
  function normalizeExtPanelCfg(cfg) {
    const def = extDefaultPanelConfig();
    cfg = cfg && typeof cfg === 'object' ? cfg : {};
    const known = new Set(EXT_MODULES.map(m => m.id));
    const order = [];
    (Array.isArray(cfg.order) ? cfg.order : []).forEach(id => {
      if (known.has(id) && order.indexOf(id) < 0) order.push(id);
    });
    EXT_MODULES.forEach(m => { if (order.indexOf(m.id) < 0) order.push(m.id); });
    const enabled = {};
    EXT_MODULES.forEach(m => {
      enabled[m.id] = (cfg.enabled && typeof cfg.enabled[m.id] === 'boolean') ? cfg.enabled[m.id] : def.enabled[m.id];
    });
    return { order, enabled };
  }
  const defaultSettings = { theme: 'light', aiMode: 'visible', offline: false, rawAddr: '127.0.0.1:9222', rawEnabled: false, terminalFontSize: 13, extPanel: extDefaultPanelConfig() };
  const state = {
    booted: false,
    version: '', dataDir: '', mode: '',
    settings: Object.assign({}, defaultSettings),
    raw: { enabled: false, endpoint: '', token: '', mode: 'visible' },
    sessions: [], tunnels: [], services: [], plugins: [],
    timeline: [], tlCounts: { all: 0, ai: 0, human: 0, plugin: 0, system: 0 }, tlFilter: '',
    rawLog: [],
    currentId: null,
    page: 'work', workView: 'term',
    extOpen: true,
    extTty: new Map(),
    extSnippets: [
      { cat: '信息收集', text: 'id; uname -a; hostname -I', label: '基础环境' },
      { cat: '信息收集', text: 'cat /etc/hosts; cat /etc/passwd | tail -n 5', label: '主机信息' },
      { cat: '信息收集', text: 'php -v; php -i | grep -E "disable_functions|open_basedir"', label: 'PHP 配置' },
      { cat: '网络', text: 'ss -lntp || netstat -lntp', label: '监听端口' },
      { cat: '网络', text: 'ip addr 2>/dev/null || ifconfig', label: '网卡地址' },
      { cat: '文件', text: 'find /var/www -maxdepth 3 -type f -name "*.conf" 2>/dev/null', label: '查找配置' },
      { cat: '权限', text: 'sudo -n -l 2>/dev/null; find / -perm -4000 -type f 2>/dev/null | head', label: '权限线索' }
    ],
    cwdBySession: new Map(),
    files: [], filesLoadedFor: null, filesLoading: false, filesErr: '', selFile: null,
    termHist: new Map(), revBuf: new Map(), selfExec: new Map(), cmdHist: new Map(),
    termLine: '', cmdIdx: -1, screenLoading: new Set(),
    latency: new Map(),
    xfers: [], xferSeq: 0,
    activeSvcId: null,
    tunPreflight: new Map(),
    plugResult: new Map(),
    gen: { lang: 'php', kind: 'mini', code: '', filename: '', size: 0, sha: '', warnings: [], err: '', seq: 0, timer: null, loading: false },
    update: { status: null, checking: false, applying: false, phase: '', msg: '', pct: 0 },
    timers: {}
  };
  const svcStates = new Map();
  let filesReqSeq = 0;
  let editorCtx = null;

  /* ============================================================
   * 主题 / 设置
   * ============================================================ */
  function setThemeLocal(theme, silent) {
    theme = theme === 'dark' ? 'dark' : 'light';
    root.dataset.theme = theme;
    $('#themeBtn').title = theme === 'light' ? '切换深色主题' : '切换浅色主题';
    $$('[data-set-theme]').forEach(b => b.classList.toggle('active', b.dataset.setTheme === theme));
    if (!silent) toast(theme === 'light' ? '已切换：暖纸浅色' : '已切换：暖黑暗色');
  }
  function saveSettings(patch, opts) {
    opts = opts || {};
    const next = Object.assign({}, state.settings, patch);
    return rpc('SaveSettings', next).then(() => {
      state.settings = next;
      renderSettings();
      if (!opts.silent) toast(opts.toast || '设置已保存');
      return true;
    }).catch(async (e) => {
      toast('保存设置失败：' + (e.message || e));
      try {
        const s = await rpc('GetSettings');
        if (s) { state.settings = Object.assign({}, state.settings, s); renderSettings(); }
      } catch (_) { /* ignore */ }
      return false;
    });
  }
  function changeTheme(theme) {
    setThemeLocal(theme, true);
    saveSettings({ theme });
  }

  function renderSettings() {
    const s = state.settings;
    setThemeLocal(s.theme, true);
    const modeSel = $('#aiMode');
    if (modeSel) modeSel.value = s.aiMode === 'silent' ? 'silent' : 'visible';
    $('#setAiModeBadge').textContent = s.aiMode === 'silent' ? '静默模式' : '可见模式';
    $('#rfMode').textContent = s.aiMode === 'silent' ? '静默' : '可见';
    const off = $('#offlineSw');
    off.classList.toggle('on', !!s.offline);
    off.setAttribute('aria-pressed', String(!!s.offline));
    $('#setOfflineVal').textContent = s.offline ? '开启' : '关闭';
    $('#setDataDir').textContent = state.dataDir || '—';
    $('#setMode').textContent = state.mode === 'desktop' ? '桌面端' : (state.mode === 'headless' ? 'HTTP 服务' : '—');
    const ver = 'Logos ' + (state.version || '');
    $('#setVersion').textContent = ver;
    $('#sbVer').textContent = ver.trim();
    renderUpdateUI();
    renderRawUI();
  }
  function fmtBytes(n) {
    n = Number(n) || 0;
    if (n <= 0) return '';
    if (n < 1024) return n + ' B';
    if (n < 1024 * 1024) return Math.round(n / 1024) + ' KB';
    if (n < 1024 * 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + ' MB';
    return (n / (1024 * 1024 * 1024)).toFixed(2) + ' GB';
  }
  const updatePhaseText = { start: '准备更新', download: '下载中', verify: '校验中', install: '安装中', restart: '正在重启', done: '已完成', error: '更新失败' };
  function renderUpdateUI() {
    const cur = $('#updateCurrent'), badge = $('#updateBadge'), txt = $('#updateStatusText');
    const btnCheck = $('#updateCheck'), btnApply = $('#updateApply');
    if (!cur || !badge || !txt || !btnCheck || !btnApply) return;
    const u = state.update;
    const st = u.status;
    cur.textContent = 'Logos ' + (state.version || '—');
    btnCheck.disabled = u.checking || u.applying;
    btnCheck.textContent = u.checking ? '检查中…' : '检查更新';
    const canApply = !!(st && st.hasUpdate && st.canAutoUpdate) && !u.applying;
    btnApply.hidden = !(st && st.hasUpdate);
    btnApply.disabled = !canApply;
    btnApply.textContent = u.applying ? '更新中…' : '立即更新';
    const prog = $('#updateProgress'), bar = $('#updateProgressBar');
    if (prog && bar) {
      prog.hidden = !u.applying;
      bar.style.width = Math.max(0, Math.min(100, Number(u.pct) || 0)) + '%';
    }
    if (u.applying) {
      badge.textContent = updatePhaseText[u.phase] || '更新中';
      txt.textContent = (u.msg || '更新中…') + ' · ' + (Number(u.pct) || 0) + '%';
      return;
    }
    if (!st) {
      badge.textContent = '未检查';
      txt.textContent = '尚未检查更新';
      return;
    }
    if (st.hasUpdate) {
      badge.textContent = '可更新';
      let line = st.note || ('发现新版本 ' + (st.latest || ''));
      if (st.downloadSize > 0) {
        line += ' · 下载约 ' + fmtBytes(st.downloadSize) + '（' + (st.patchAsset ? '增量补丁' : '完整程序') + '）';
      }
      txt.textContent = line;
    } else {
      badge.textContent = (st.note && st.note.indexOf('最新') >= 0) ? '已是最新' : '未更新';
      txt.textContent = st.note || '已是最新版本';
    }
  }
  async function checkUpdate() {
    if (state.update.checking || state.update.applying) return;
    state.update.checking = true;
    renderUpdateUI();
    try {
      const st = await rpc('CheckUpdate');
      if (st && typeof st === 'object') {
        st.hasUpdate = !!st.hasUpdate;
        st.canAutoUpdate = !!st.canAutoUpdate;
        st.downloadSize = Number(st.downloadSize) || 0;
        st.fullSize = Number(st.fullSize) || 0;
        state.update.status = st;
      } else {
        state.update.status = null;
      }
      const note = state.update.status && state.update.status.note;
      toast(note || '检查更新完成');
    } catch (e) {
      toast('检查更新失败：' + (e.message || e));
    }
    state.update.checking = false;
    renderUpdateUI();
  }
  async function applyUpdate() {
    const st = state.update.status;
    if (!st || !st.hasUpdate || state.update.applying) return;
    if (!st.canAutoUpdate) { toast('安装目录不可写，请手动下载更新包替换主程序'); return; }
    state.update.applying = true;
    state.update.phase = 'start';
    state.update.msg = '准备更新…';
    state.update.pct = 0;
    renderUpdateUI();
    try {
      await rpc('ApplyUpdate');
      state.update.applying = false;
      renderUpdateUI();
    } catch (e) {
      state.update.applying = false;
      state.update.msg = '';
      toast('更新失败：' + (e.message || e));
      renderUpdateUI();
    }
  }
  function renderRawUI() {
    const r = state.raw || {};
    const on = !!r.enabled;
    const btn = $('#rawBtn');
    btn.classList.toggle('on', on);
    btn.setAttribute('aria-pressed', String(on));
    $('#rawBtnLabel').textContent = on ? 'AI 接管中' : 'AI 接管';
    const st = $('#setRawStatus');
    st.textContent = on ? ('已开放 · ' + (r.endpoint || '')) : '未开放';
    st.className = 'set-val ' + (on ? 'on' : 'off');
    const ep = r.endpoint || ('http://' + (state.settings.rawAddr || '127.0.0.1:9222'));
    $('#setRawEndpoint').textContent = ep + ' · 仅本机 · ' + (on && r.token ? 'Bearer token 已签发' : 'Bearer token');
    const sb = $('#sbRaw');
    sb.classList.toggle('on', on);
    const shortEp = String(r.endpoint || state.settings.rawAddr || '').replace(/^https?:\/\//, '');
    sb.querySelector('.sbtxt').textContent = on ? ('RAW ' + shortEp + ' · 已开放') : 'RAW · 未开放';
    if (!on) $('#rawFeed').classList.remove('on');
  }
  let rawLogTimer = null;
  function scheduleRawLogRefresh() {
    clearTimeout(rawLogTimer);
    rawLogTimer = setTimeout(loadRawLog, 350);
  }
  async function loadRawLog() {
    try {
      const list = await rpc('RawLog', 50);
      state.rawLog = Array.isArray(list) ? list : [];
    } catch (e) { return; }
    renderRawLog();
  }
  function renderRawLog() {
    const box = $('#rawLogBox');
    const list = state.rawLog || [];
    if (!list.length) {
      box.classList.remove('has');
      box.textContent = '尚无外部操作记录';
      return;
    }
    box.classList.add('has');
    const lines = list.slice().reverse().map(ev => {
      return fmtClock(ev.ts) + ' ' + (ev.action || '') + ' | ' + (ev.summary || '') + ' | ' + (ev.ok ? 'OK' : 'ERR');
    });
    box.textContent = lines.join('\n');
    box.scrollTop = box.scrollHeight;
  }
  function buildPrompt() {
    const r = state.raw || {};
    if (!r.enabled || !r.token) return '';
    const ep = String(r.endpoint || ('http://' + (state.settings.rawAddr || '127.0.0.1:9222'))).replace(/\/+$/, '');
    const mode = state.settings.aiMode === 'silent' ? 'silent（静默执行）' : 'visible（界面可见）';
    return [
      '你是 Logos 的 AI 接管者。当前接管模式：' + mode + '。',
      '端点：POST ' + ep + '/raw',
      '鉴权：Authorization: Bearer ' + r.token,
      'Content-Type: application/json',
      '请求体：{"action":"<action>","params":{...},"intent":{"hypothesis":"假设","expected":"期望","criteria":"判据","evidence":"L1"}}',
      '可用 actions：health, screen, exec-visible, file.list, file.read, file.write, file.delete, file.mkdir, session.list, tunnel.list, tunnel.start, tunnel.stop, service.call, plugin.invoke, plugin.list',
      '示例：{"action":"health","params":{}}',
      '示例：{"action":"exec-visible","params":{"sessionId":"<id>","command":"id"},"intent":{"hypothesis":"...","expected":"...","criteria":"...","evidence":"L1"}}'
    ].join('\n');
  }
  async function toggleRaw() {
    const next = !state.raw.enabled;
    const btn = $('#rawBtn');
    btn.disabled = true;
    try {
      const info = await rpc('SetRawEnabled', next);
      if (info && typeof info === 'object') state.raw = Object.assign({ enabled: next }, state.raw, info);
      else state.raw = Object.assign({}, state.raw, { enabled: next });
      state.settings.rawEnabled = !!state.raw.enabled;
      renderRawUI();
      toast(next ? ('AI 接管已开放 · ' + (state.raw.endpoint || '')) : 'AI 接管已关闭，token 已吊销');
      scheduleRawLogRefresh();
    } catch (e) {
      toast((next ? '开启' : '关闭') + ' AI 接管失败：' + (e.message || e));
      try {
        const info = await rpc('GetRawInfo');
        if (info) { state.raw = Object.assign({}, state.raw, info); renderRawUI(); }
      } catch (_) { /* ignore */ }
    }
    btn.disabled = false;
  }
  async function refreshRawInfo() {
    try {
      const info = await rpc('GetRawInfo');
      if (info && typeof info === 'object') { state.raw = Object.assign({}, state.raw, info); renderRawUI(); }
    } catch (_) { /* ignore */ }
  }

  /* ============================================================
   * 悬浮 RAW 事件流
   * ============================================================ */
  let feedTimer = null;
  function feed(action, detail, ok) {
    ok = ok !== false;
    const body = $('#rawFeedBody');
    if (!body) return;
    const line = el('div', 'rf-line');
    line.appendChild(el('span', 'rft', new Date().toTimeString().slice(0, 8)));
    line.appendChild(el('span', 'ev', action || 'raw'));
    line.appendChild(document.createTextNode(' '));
    line.appendChild(el('span', 'rfd', detail || ''));
    line.appendChild(document.createTextNode(' '));
    line.appendChild(el('span', 'rfok' + (ok ? '' : ' err'), ok ? 'OK' : 'ERR'));
    body.appendChild(line);
    while (body.children.length > 30) body.removeChild(body.firstChild);
    body.scrollTop = body.scrollHeight;
    $('#rawFeed').classList.add('on');
    clearTimeout(feedTimer);
    feedTimer = setTimeout(() => $('#rawFeed').classList.remove('on'), 5000);
  }

  /* ============================================================
   * 页面与视图切换
   * ============================================================ */
  const pageNames = { work: '工作台', targets: '目标', timeline: '时间线', plugins: '插件', settings: '设置' };
  function showPage(name) {
    if (!pageNames[name]) name = 'work';
    state.page = name;
    $$('.rail-btn[data-nav]').forEach(b => b.classList.toggle('active', b.dataset.nav === name));
    $$('.page').forEach(p => { p.hidden = p.id !== 'page-' + name; });
    $('#crumbPage').textContent = pageNames[name];
    if (name === 'timeline') loadTimeline();
    if (name === 'plugins') loadPlugins({ silent: true });
    if (name === 'settings') { scheduleRawLogRefresh(); refreshRawInfo(); }
    if (name === 'targets') renderTargets();
  }
  function showWorkView(name) {
    if (!['term', 'files', 'tunnels', 'services'].includes(name)) name = 'term';
    state.workView = name;
    $$('.wvtab').forEach(t => {
      const on = t.dataset.wvTab === name;
      t.classList.toggle('active', on);
      t.setAttribute('aria-selected', String(on));
    });
    $$('.wv').forEach(v => { v.hidden = v.id !== 'view-' + name; });
    if (name === 'term') {
      const cur = currentSession();
      if (cur && isStableShell(cur)) {
        requestAnimationFrame(() => { fitXterm(); if (xterm && !preInputOpen()) { try { xterm.focus(); } catch (e) { /* ignore */ } } });
      }
    }
    if (name === 'tunnels') renderTunnels();
    if (name === 'files') {
      if (state.currentId && state.filesLoadedFor !== state.currentId) loadFilesForCurrent(true, { fallbackDot: true });
      else renderFiles();
    }
    if (name === 'services') showActiveService();
  }

  /* ============================================================
   * 会话模型辅助
   * ============================================================ */
  function currentSession() { return state.sessions.find(s => s.id === state.currentId) || null; }
  function isBind(s) { return !!s && s.kind === 'bind'; }
  function isHTTPChannel(s) { return isBind(s) && !!(s.extra && s.extra.transport === 'http'); }
  function isReverse(s) { return !!s && (s.kind === 'reverse' || (s.lang === 'shell' && s.kind !== 'bind')); }
  function isStableShell(s) { return isReverse(s) || isBind(s); }
  function shellTypeInfo(s) {
    if (!s) return { key: '', label: '—', cls: '', short: '—' };
    if (isReverse(s)) return { key: 'reverse', label: '反向 Shell', cls: 'rev', short: '反' };
    if (isBind(s)) return { key: 'bind', label: isHTTPChannel(s) ? '正向 Shell · HTTP' : '正向 Shell', cls: 'bind', short: '正' };
    if (s.kind === 'listener') return { key: 'listener', label: '监听', cls: 'lst', short: '监' };
    return { key: 'webshell', label: 'WebShell', cls: 'ws', short: 'Web' };
  }
  function shellTypeTagHtml(s) {
    const t = shellTypeInfo(s);
    const cls = t.key === 'webshell' ? 'shell-ws' : (t.key === 'reverse' ? 'shell-rev' : (t.key === 'bind' ? 'shell-bind' : ''));
    return '<span class="tag ' + cls + '" style="height:18px;line-height:16px;font-size:9.5px;padding:0 6px">' + esc(t.label) + '</span>';
  }
  function originSessionOf(s) {
    if (!s || !s.extra || !s.extra.originSessionId) return null;
    return state.sessions.find(x => x.id === s.extra.originSessionId) || null;
  }
  function isWebshell(s) { return !!s && s.kind === 'webshell'; }
  function stableAgentProto(s) {
    const raw = s && s.extra ? s.extra.agentProto : '';
    const n = parseInt(raw, 10);
    return Number.isFinite(n) ? n : 0;
  }
  function stableFileSupported(s) {
    return isStableShell(s) && stableAgentProto(s) >= 3;
  }
  function stableFileEnabled(s) {
    return stableFileSupported(s) && !!(s.extra && s.extra.fileEnabled === '1');
  }
  function sessionHasBridge(s) {
    return !!s && (s.capabilities || []).includes('file:cmd') && !!(s.extra && s.extra.cmdBridge === '1');
  }
  function sessionHasFile(s) {
    if (!s) return false;
    if (isStableShell(s)) return stableFileEnabled(s);
    if (!isWebshell(s)) return false;
    const caps = s.capabilities || [];
    if (caps.includes('file') || caps.includes('file:cmd')) return true;
    if (caps.length === 0) {
      // Legacy sessions may lack capabilities; cmd_* and full remain exec-only.
      return ['mini_raw', 'mini_base64', 'mini_obf', 'logos'].includes(s.payload);
    }
    return false;
  }
  function sessionCwd(s) {
    if (!s) return '/';
    if (isStableShell(s)) return '~';
    if (!state.cwdBySession.has(s.id)) state.cwdBySession.set(s.id, '/var/www/html');
    return state.cwdBySession.get(s.id);
  }
  function fileCwd(s) {
    if (!s) return '/';
    if (isStableShell(s)) {
      if (!state.cwdBySession.has(s.id)) state.cwdBySession.set(s.id, '.');
      return state.cwdBySession.get(s.id);
    }
    return sessionCwd(s);
  }
  function stateInfo(s) {
    const st = (s && s.state) || 'offline';
    if (st === 'online') return { text: '在线', cls: 'ok', dot: 'ok' };
    if (st === 'degraded') return { text: '降级', cls: 'warn', dot: 'warn pulse' };
    if (st === 'listening') return { text: '等待回连', cls: 'warn', dot: 'warn pulse' };
    return { text: '离线', cls: '', dot: '' };
  }
  function levelOf(s) {
    if (!s) return '';
    if (isStableShell(s)) return '';
    const caps = s.capabilities || [];
    if (caps.includes('pty')) return 'L2 原生 Shell';
    if (caps.includes('tunnel')) return 'L2 原生 Shell';
    if (caps.includes('file')) return 'L1 文件与命令';
    if (caps.includes('exec')) return 'L0 终端';
    return '';
  }
  function urlDisplay(s) {
    if (!s) return '—';
    return String(s.url || '—');
  }
  function shortAddr(addr) {
    addr = String(addr || '');
    if (!addr) return '';
    return addr.replace(/^(127\.0\.0\.1|0\.0\.0\.0|localhost):/, ':');
  }
  function kindLabel(k) { return k === 'socks5' ? 'SOCKS5' : (k === 'forward' ? 'FWD' : (k === 'listen' ? 'LSTN' : String(k || '').toUpperCase())); }
  function tunStateInfo(t) {
    const st = (t && t.state) || 'stopped';
    if (st === 'running') return { text: '运行中', cls: 'ok' };
    if (st === 'error') return { text: '错误', cls: 'err' };
    return { text: '已停止', cls: '' };
  }
  function svcStateInfo(sv) {
    const st = (sv && sv.state) || 'unknown';
    if (st === 'online') return { text: '在线', cls: 'ok' };
    if (st === 'offline') return { text: '离线', cls: 'err' };
    return { text: '待测试', cls: '' };
  }
  function svcIcon(sv) {
    const map = { redis: 'Re', mysql: 'My', ftp: 'Ft', ssh: 'SS', smb: 'SM', memcached: 'Me', mongodb: 'Mo', elasticsearch: 'ES' };
    if (map[sv.type]) return map[sv.type];
    return String(sv.name || sv.type || '??').slice(0, 2).toUpperCase();
  }
  function promptHtml(s) {
    if (!s) return '<span class="ps1">logos</span>:<span class="pwd">~</span><span class="sig">$ </span>';
    if (isStableShell(s)) {
      const h = hostOf(s.url) !== '—' ? hostOf(s.url) : (s.name || s.id);
      const who = isBind(s) ? 'bind' : 'shell';
      return '<span class="ps1">' + who + '@' + esc(h) + '</span>:<span class="pwd">~</span><span class="sig">$ </span>';
    }
    return '<span class="ps1">www-data@' + esc(s.name || s.id) + '</span>:<span class="pwd">' + esc(sessionCwd(s)) + '</span><span class="sig">$ </span>';
  }

  /* ============================================================
   * 数据加载：sessions / tunnels / services / timeline / plugins
   * ============================================================ */
  async function loadSessions(opts) {
    opts = opts || {};
    try {
      const list = await rpc('ListSessions');
      state.sessions = Array.isArray(list) ? list : [];
    } catch (e) {
      if (!opts.silent) toast('加载会话失败：' + (e.message || e));
      renderTree();
      return;
    }
    if (state.currentId && !state.sessions.some(s => s.id === state.currentId)) {
      state.currentId = null; state.filesLoadedFor = null; state.files = []; state.selFile = null;
    }
    const switched = !state.currentId && state.sessions.length > 0;
    if (switched) {
      state.currentId = state.sessions[0].id;
      state.filesLoadedFor = null; state.files = []; state.selFile = null;
    }
    renderTree();
    renderHeader();
    updateCounts();
    renderTargets();
    renderTunnels();
    populateTunSessionSelect();
    populateSvcTunnelSelect();
    if (switched) {
      renderTerm();
      loadFilesForCurrent(true, { fallbackDot: true });
    } else if (state.currentId && state.filesLoadedFor !== state.currentId) {
      loadFilesForCurrent(true, { fallbackDot: true });
    } else {
      renderFiles();
    }
    if (!state.currentId) { renderTerm(); renderFiles(); }
  }
  function scheduleSessionsRefresh() {
    clearTimeout(state.timers.sess);
    state.timers.sess = setTimeout(() => loadSessions({ silent: true }), 260);
  }
  async function loadTunnels(opts) {
    opts = opts || {};
    try {
      const list = await rpc('ListTunnels');
      state.tunnels = Array.isArray(list) ? list : [];
    } catch (e) {
      if (!opts.silent) toast('加载隧道失败：' + (e.message || e));
      return;
    }
    renderTunnels();
    populateTunSessionSelect();
    populateSvcTunnelSelect();
    renderServicesList();
    if (state.page === 'work' && state.workView === 'services') showActiveService();
    renderAssets();
  }
  function scheduleTunnelsRefresh() {
    clearTimeout(state.timers.tun);
    state.timers.tun = setTimeout(() => loadTunnels({ silent: true }), 260);
  }
  async function loadServices(opts) {
    opts = opts || {};
    try {
      const list = await rpc('ListServices');
      state.services = Array.isArray(list) ? list : [];
    } catch (e) {
      if (!opts.silent) toast('加载服务失败：' + (e.message || e));
      return;
    }
    if (state.activeSvcId && !state.services.some(s => s.id === state.activeSvcId)) state.activeSvcId = null;
    if (!state.activeSvcId && state.services.length) state.activeSvcId = state.services[0].id;
    renderServicesList();
    showActiveService();
    renderAssets();
  }
  async function loadTimeline() {
    const filter = state.tlFilter || '';
    try {
      const list = await rpc('ListTimeline', 200, filter);
      state.timeline = Array.isArray(list) ? list : [];
      if (!filter) {
        state.tlCounts.all = state.timeline.length;
        const c = { ai: 0, human: 0, plugin: 0, system: 0 };
        state.timeline.forEach(ev => { if (c[ev.actor] !== undefined) c[ev.actor]++; });
        state.tlCounts.ai = c.ai; state.tlCounts.human = c.human; state.tlCounts.plugin = c.plugin; state.tlCounts.system = c.system;
      } else {
        state.tlCounts[filter] = state.timeline.length;
      }
    } catch (e) {
      toast('加载时间线失败：' + (e.message || e));
    }
    renderTimeline();
    fillIntents();
  }
  function scheduleTimelineRefresh() {
    clearTimeout(state.timers.tl);
    state.timers.tl = setTimeout(() => loadTimeline(), 420);
  }
  async function loadPlugins(opts) {
    opts = opts || {};
    try {
      const list = await rpc('ListPlugins');
      state.plugins = Array.isArray(list) ? list : [];
    } catch (e) {
      if (!opts.silent) toast('加载插件失败：' + (e.message || e));
      renderPlugins();
      return;
    }
    renderPlugins();
  }
  function schedulePluginsRefresh() {
    clearTimeout(state.timers.plug);
    state.timers.plug = setTimeout(() => loadPlugins({ silent: true }), 400);
  }

  /* ============================================================
   * 会话树 + 会话头 + 计数
   * ============================================================ */
  const ICO_CHEV = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"/></svg>';
  const ICO_DIR = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><path d="M3.5 6.5A1.5 1.5 0 0 1 5 5h4l2 2h8a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/></svg>';
  const ICO_FILE = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><path d="M6 3.5h7.5L18 8v12.5H6z"/><path d="M13.5 3.5V8H18"/></svg>';

  function sessionKind(s) {
    const t = shellTypeInfo(s);
    if (isReverse(s)) return { cls: 'rev', text: '反向' };
    if (isBind(s)) return { cls: 'bind', text: '正向' };
    return { cls: 'ws', text: 'Web' };
  }
  function sessionLabel(s) {
    const name = s.name || s.id;
    if (isStableShell(s)) return name;
    const h = hostOf(s.url);
    if (h && h !== '—' && !String(name).includes(h) && s.kind !== 'reverse') return h + ' · ' + name;
    return name;
  }
  function tunnelNode(t, sid, lvl, standalone) {
    const b = el('button', 'snode ' + lvl);
    b.type = 'button';
    b.setAttribute('role', 'treeitem');
    b.dataset.tun = t.id;
    b.dataset.wv = 'tunnels';
    if (sid) b.dataset.session = sid; else b.dataset.standalone = '1';
    const running = t.state === 'running';
    b.appendChild(el('span', 'dot ' + (running ? 'ok' : (t.state === 'error' ? 'err' : ''))));
    b.appendChild(el('span', 'kind ' + (standalone ? 'lst' : 'tun'), kindLabel(t.kind)));
    let text;
    if (t.kind === 'forward') text = shortAddr(t.listenAddr) + ' → ' + (t.targetAddr || '—');
    else if (t.kind === 'socks5') text = shortAddr(t.listenAddr) + (t.targetAddr ? ' → ' + t.targetAddr : '');
    else text = '监听 ' + (t.listenAddr || '—');
    b.appendChild(el('span', 'nm', text));
    b.title = (t.name || t.id) + ' · ' + (t.state || 'stopped');
    return b;
  }
  function renderTree() {
    const box = $('#sessTree');
    box.innerHTML = '';
    const groups = new Map();
    state.sessions.forEach(s => {
      const g = String(s.group || '').trim() || '未分组';
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g).push(s);
    });
    const sessIds = new Set(state.sessions.map(s => s.id));
    const bySession = new Map();
    const standalone = [];
    state.tunnels.forEach(t => {
      if (t.kind === 'listen' && (!t.sessionId || !sessIds.has(t.sessionId))) { standalone.push(t); return; }
      if (t.sessionId && sessIds.has(t.sessionId)) {
        if (!bySession.has(t.sessionId)) bySession.set(t.sessionId, []);
        bySession.get(t.sessionId).push(t);
      } else {
        standalone.push(t);
      }
    });
    if (!state.sessions.length && !standalone.length) {
      box.innerHTML = '<div class="empty"><b>暂无会话</b>点击右上角 + 新建连接</div>';
      return;
    }
    const addRoot = (name) => {
      const r = el('div', 'sroot');
      r.innerHTML = ICO_CHEV;
      r.appendChild(el('span', '', name));
      box.appendChild(r);
    };
    groups.forEach((list, g) => {
      addRoot(g);
      list.forEach(s => {
        const st = stateInfo(s);
        const k = sessionKind(s);
        const b = el('button', 'snode lvl1' + (s.id === state.currentId ? ' sel' : ''));
        b.type = 'button';
        b.setAttribute('role', 'treeitem');
        b.dataset.session = s.id;
        b.dataset.node = 'session';
        b.appendChild(el('span', 'dot ' + st.dot));
        b.appendChild(el('span', 'kind ' + k.cls, k.text));
        const wrap = el('span', 'sn-wrap');
        wrap.appendChild(el('span', 'nm', sessionLabel(s)));
        if (s.note) {
          wrap.appendChild(el('span', 'sn-note', s.note));
          b.classList.add('has-note');
        }
        b.appendChild(wrap);
        b.title = (s.name || s.id) + ' · ' + (s.url || '') + ' · ' + st.text + (s.note ? '\n备注：' + s.note : '');
        box.appendChild(b);
        (bySession.get(s.id) || []).forEach(t => box.appendChild(tunnelNode(t, s.id, 'lvl2', false)));
      });
    });
    if (standalone.length) {
      addRoot('监听与隧道');
      standalone.forEach(t => box.appendChild(tunnelNode(t, t.sessionId && sessIds.has(t.sessionId) ? t.sessionId : '', 'lvl1', true)));
    }
  }
  function renderHeader() {
    const s = currentSession();
    if (!s) {
      $('#hName').textContent = '未选择会话';
      ['hType', 'hLang', 'hState', 'hLevel'].forEach(id => { const el = $('#' + id); if (el) el.hidden = true; });
      $('#hDot').className = 'dot';
      $('#hAddr').textContent = '—';
      $('#hCaps').innerHTML = '';
      $('#hLat').textContent = '';
      $('#fsSess').textContent = '—';
      $('#wvSess').textContent = '—';
      $('#wvTunSess').textContent = '—';
      $('#wvSvcSess').textContent = '—';
      $('#crumbGroup').textContent = '—';
      $('#sbConn').textContent = '未选择会话';
      $('#sbDot').className = 'dot';
      $('#sbAddr').textContent = '—';
      $('#sbLat').textContent = '延迟 —';
      $('#hNoteLine').hidden = true;
      renderExtensionPanel();
      return;
    }
    const st = stateInfo(s);
    const lv = levelOf(s);
    $('#hName').textContent = s.name || s.id;
    const ti = shellTypeInfo(s);
    const typeEl = $('#hType');
    if (typeEl) {
      typeEl.hidden = false;
      typeEl.textContent = ti.label;
      typeEl.className = 'tag ' + (ti.key === 'webshell' ? 'shell-ws' : (ti.key === 'reverse' ? 'shell-rev' : (ti.key === 'bind' ? 'shell-bind' : '')));
    }
    const lang = $('#hLang');
    lang.hidden = false;
    lang.textContent = isStableShell(s) ? 'SHELL' : String(s.lang || 'php').toUpperCase();
    const hs = $('#hState');
    hs.hidden = false;
    hs.textContent = st.text;
    hs.className = 'tag ' + st.cls;
    const lvEl = $('#hLevel');
    if (lv) { lvEl.hidden = false; lvEl.textContent = lv; } else lvEl.hidden = true;
    $('#hDot').className = 'dot ' + st.dot;
    $('#hAddr').textContent = urlDisplay(s) + ' · ' + sessionCwd(s);
    $('#hCaps').innerHTML = (s.capabilities || []).length
      ? (s.capabilities || []).map(c => '<span class="cap"><i></i>' + esc(c) + '</span>').join(' ')
      : '<span class="faint">未探测能力</span>';
    const lat = state.latency.get(s.id);
    $('#hLat').textContent = lat !== undefined ? '延迟 ' + lat + ' ms' : '';
    $('#fsSess').textContent = s.name || s.id;
    $('#wvSess').textContent = (s.name || s.id) + (lv ? ' · ' + lv : '');
    $('#wvTunSess').textContent = s.name || s.id;
    $('#wvSvcSess').textContent = s.name || s.id;
    $('#crumbGroup').textContent = String(s.group || '').trim() || '会话';
    $('#sbConn').textContent = (isStableShell(s) ? shellTypeInfo(s).label + ' · ' : '已连接 ') + (s.name || s.id);
    $('#sbDot').className = 'dot ' + st.dot;
    $('#sbAddr').textContent = urlDisplay(s);
    $('#sbLat').textContent = '延迟 ' + (lat !== undefined ? lat + ' ms' : '—');
    $('#hNoteLine').hidden = false;
    $('#hNote').textContent = s.note || '添加备注…';
    renderExtensionPanel();
  }
  function updateCounts() {
    const online = state.sessions.filter(s => s.state === 'online').length;
    $('#sessCount').textContent = String(state.sessions.length);
    $('#wsOnline').textContent = online + ' 会话在线';
    $('#wsDot').className = 'dot ' + (online ? 'ok' : '');
    $('#sbSessCount').textContent = '会话 ' + state.sessions.length;
    const cur = currentSession();
    $('#tabFilesCount').textContent = String(sessionHasFile(cur) ? state.files.length : 0);
    const tabFiles = $('.wvtab[data-wv-tab="files"]');
    if (tabFiles) tabFiles.classList.toggle('need-upgrade', !!cur && isWebshell(cur) && !sessionHasFile(cur));
    $('#tabTunCount').textContent = String(tunnelsForView().length);
    $('#tabSvcCount').textContent = String(state.services.length);
    const running = state.tunnels.filter(t => t.state === 'running').length;
    $('#sbTunCount').textContent = '隧道 ' + running + '/' + state.tunnels.length;
    $('#sbAudit').textContent = '审计 ' + (state.tlCounts.all || state.timeline.length) + ' 条';
  }

  /* ============================================================
   * 会话选择 / 新建 / 编辑 / 删除
   * ============================================================ */
  function selectSession(id) {
    const s = state.sessions.find(x => x.id === id);
    if (!s) return;
    const changed = state.currentId !== id;
    if (changed) { state.termLine = ''; state.cmdIdx = -1; closePreInput(); }
    state.currentId = id;
    state.selFile = null;
    renderTree();
    renderHeader();
    updateCounts();
    renderTunnels();
    if (changed || state.filesLoadedFor !== id) {
      state.files = []; state.filesErr = ''; state.filesLoadedFor = null;
      renderTerm();
      renderFiles();
      loadFilesForCurrent(true, { fallbackDot: true });
    } else {
      renderFiles();
    }
  }
  function onTreeClick(e) {
    const n = e.target.closest('.snode');
    if (!n) return;
    if (n.dataset.standalone) {
      showPage('work');
      showWorkView('tunnels');
      return;
    }
    if (n.dataset.tun) {
      if (n.dataset.session && n.dataset.session !== state.currentId) selectSession(n.dataset.session);
      showPage('work');
      showWorkView('tunnels');
      return;
    }
    if (n.dataset.session) {
      selectSession(n.dataset.session);
      showPage('work');
    }
  }
  const connModal = $('#connModal');
  let connBusy = false;
  let connDetected = null;

  const connProtocolLabels = {
    cmd_get: 'GET 命令执行壳',
    cmd_post: 'POST 命令执行壳',
    mini_raw: '一句话 · mini_raw',
    mini_base64: '一句话 · mini_base64',
    mini_obf: '一句话 · mini_obf',
    logos: 'Logos 专用 Shell'
  };

  function connResetFeedback(keepSave) {
    connDetected = null;
    $('#connTrace').hidden = true;
    $('#connResult').hidden = true;
    $('#connTraceList').innerHTML = '';
    $('#connResult').innerHTML = '';
    $('#connFootHint').textContent = '';
    $('#connDetect').disabled = false;
    $('#connDetect').textContent = '检测并连接';
    if (!keepSave) $('#connSave').hidden = true;
  }

  function connSyncBadge() {
    const manual = $('#connPayload').value !== 'auto';
    $('#connBadge').textContent = manual ? 'WebShell · 手动' : 'WebShell · 自动识别';
  }

  function openConnModal(session) {
    const editing = !!session;
    connModal.dataset.editId = editing ? session.id : '';
    $('#connTitle').textContent = editing ? '编辑连接' : '新建连接';
    $('#connUrl').value = editing ? (session.url || '') : '';
    $('#connParam').value = editing ? (session.param || '') : '';
    $('#connName').value = editing ? (session.name || '') : '';
    $('#connPassword').value = editing ? (session.password || '') : '';
    $('#connProxy').value = editing ? (session.proxy || '') : '';
    const payloads = ['cmd_get', 'cmd_post', 'mini_raw', 'mini_base64', 'mini_obf', 'logos'];
    const known = editing && payloads.includes(session.payload);
    $('#connPayload').value = known ? session.payload : 'auto';
    $('#connMethod').value = 'auto';
    $('#connEncode').value = 'auto';
    $('#connDelete').hidden = !editing;
    connResetFeedback(editing);
    $('#connSave').textContent = editing ? '保存' : '保存并连接';
    if (editing) $('#connSave').hidden = false;
    $('#connAdv').open = known;
    connSyncBadge();
    connModal.hidden = false;
    setTimeout(() => { (editing ? $('#connName') : $('#connUrl')).focus(); }, 0);
  }
  function closeConnModal() { connModal.hidden = true; connModal.dataset.editId = ''; }

  function renderConnAttempts(attempts) {
    const list = $('#connTraceList');
    list.innerHTML = '';
    (attempts || []).forEach(a => {
      const row = document.createElement('div');
      row.className = 'conn-step ' + (a.ok ? 'ok' : 'fail');
      const title = a.stage === 'cmd'
        ? (a.method + ' 探针')
        : (a.stage === 'eval' ? ('Eval 探针 · ' + a.adapter) : ('AES 握手 · ' + a.adapter));
      const detail = (a.detail || '') + (typeof a.latencyMs === 'number' && a.latencyMs > 0 ? ' · ' + a.latencyMs + 'ms' : '');
      row.innerHTML = '<span class="conn-step-ico">' + (a.ok ? '✓' : '×') + '</span>'
        + '<div class="conn-step-main"><div class="conn-step-title">' + esc(title) + '</div>'
        + '<div class="conn-step-detail">' + esc(detail) + '</div></div>';
      list.appendChild(row);
    });
  }

  function renderConnResult(res) {
    const box = $('#connResult');
    box.hidden = false;
    if (res && res.ok) {
      box.className = 'conn-result';
      const caps = (res.capabilities || []).map(c => '<span class="conn-res-cap">' + esc(c) + '</span>').join(' ');
      box.innerHTML = '<div class="conn-result-head">'
        + '<span class="conn-res-tag">识别成功</span>'
        + '<span class="conn-res-title">' + esc(connProtocolLabels[res.adapter] || res.adapter) + '</span>'
        + '<span class="conn-res-proto">' + esc(res.adapter) + ' · ' + esc(res.param) + '</span>'
        + '</div><div class="conn-res-grid">'
        + '<div class="conn-res-kv"><span>请求方式</span><b>' + esc(res.method || '') + '</b></div>'
        + '<div class="conn-res-kv"><span>参数名称</span><b>' + esc(res.param || '') + '</b></div>'
        + '<div class="conn-res-kv"><span>耗时</span><b>' + esc((res.latencyMs || 0) + 'ms') + '</b></div>'
        + '<div class="conn-res-kv"><span>能力</span><div style="display:flex;gap:4px">' + caps + '</div></div>'
        + '</div>';
    } else {
      box.className = 'conn-result bad';
      box.innerHTML = '<div class="conn-result-head"><span class="conn-res-tag">识别失败</span><span class="conn-res-title">未命中</span></div>'
        + '<div class="conn-res-grid">'
        + '<div class="conn-res-kv"><span>参数名称</span><b>' + esc((res && res.param) || $('#connParam').value.trim() || '') + '</b></div>'
        + '<div class="conn-res-kv"><span>尝试</span><b>' + esc(((res && res.attempts) || []).length) + ' 次</b></div>'
        + '</div>';
    }
  }

  async function detectConn() {
    if (connBusy) return;
    const url = $('#connUrl').value.trim();
    if (!url) { toast('请填写 URL'); $('#connUrl').focus(); return; }
    if (!/^https?:\/\//i.test(url)) { toast('URL 需要以 http:// 或 https:// 开头'); $('#connUrl').focus(); return; }
    let adapter = $('#connPayload').value;
    if (adapter === 'auto') {
      const enc = $('#connEncode').value;
      if (enc === 'base64') adapter = 'mini_base64';
      else if (enc === 'obf') adapter = 'mini_obf';
    }
    const req = {
      url,
      param: $('#connParam').value.trim(),
      password: $('#connPassword').value,
      proxy: $('#connProxy').value.trim(),
      adapter,
      method: $('#connMethod').value
    };
    connBusy = true;
    connDetected = null;
    $('#connSave').hidden = true;
    $('#connResult').hidden = true;
    $('#connResult').innerHTML = '';
    $('#connFootHint').textContent = '';
    $('#connTrace').hidden = false;
    let path = url;
    try { path = new URL(url).pathname || url; } catch (e) {}
    $('#connTraceTitle').textContent = '探测 ' + path;
    $('#connTraceState').className = 'conn-trace-state';
    $('#connTraceState').textContent = '探测中…';
    $('#connTraceList').innerHTML = '<div class="conn-step run"><span class="conn-step-ico">…</span><div class="conn-step-main"><div class="conn-step-title">探测中</div></div></div>';
    $('#connDetect').disabled = true;
    $('#connDetect').textContent = '探测中…';
    try {
      const res = await rpc('DetectSession', req);
      renderConnAttempts(res && res.attempts);
      if (res && res.ok) {
        connDetected = res;
        $('#connTraceState').className = 'conn-trace-state ok';
        $('#connTraceState').textContent = '✓ 识别完成';
        renderConnResult(res);
        $('#connSave').hidden = false;
        $('#connSave').textContent = '保存并连接';
      } else {
        $('#connTraceState').className = 'conn-trace-state err';
        $('#connTraceState').textContent = '× 未识别';
        renderConnResult(res || { attempts: [] });
        $('#connAdv').open = true;
        if (connModal.dataset.editId) $('#connSave').hidden = false;
      }
    } catch (e) {
      $('#connTraceState').className = 'conn-trace-state err';
      $('#connTraceState').textContent = '× 失败';
      $('#connTraceList').innerHTML = '';
      renderConnResult({ ok: false, param: $('#connParam').value.trim(), attempts: [] });
      toast('检测失败：' + (e.message || e));
    } finally {
      connBusy = false;
      $('#connDetect').disabled = false;
      $('#connDetect').textContent = '重新检测';
    }
  }

  async function saveConn() {
    const editId = connModal.dataset.editId || '';
    const existing = editId ? state.sessions.find(s => s.id === editId) : null;
    const url = $('#connUrl').value.trim();
    if (!url) { toast('请填写 URL'); $('#connUrl').focus(); return; }
    if (!connDetected && !existing) { toast('请先检测'); return; }
    const name = $('#connName').value.trim() || hostOf(url) || '新连接';
    let payload, param;
    if (connDetected) {
      payload = connDetected.adapter;
      param = connDetected.param || $('#connParam').value.trim();
    } else {
      payload = $('#connPayload').value === 'auto' ? (existing.payload || 'mini_raw') : $('#connPayload').value;
      param = $('#connParam').value.trim() || (existing && existing.param) || (payload === 'cmd_get' || payload === 'cmd_post' ? 'cmd' : 'lgs');
    }
    const req = existing
      ? Object.assign({}, existing)
      : { kind: 'webshell', lang: 'php', capabilities: [], state: 'offline' };
    Object.assign(req, {
      id: existing ? existing.id : '',
      name, url, lang: 'php', kind: 'webshell', payload, param,
      password: $('#connPassword').value,
      proxy: $('#connProxy').value.trim(),
      group: existing ? (existing.group || '') : ''
    });
    const btn = $('#connSave');
    btn.disabled = true;
    try {
      const saved = await rpc('SaveSession', req);
      const id = (saved && saved.id) || editId;
      btn.disabled = false;
      closeConnModal();
      toast((editId ? '已保存连接' : '已创建连接') + (id ? ' · ' + id : ''));
      await loadSessions();
      if (id && state.sessions.some(s => s.id === id)) selectSession(id);
      showPage('work');
      if (id) testSession(id);
    } catch (e) {
      btn.disabled = false;
      toast('保存失败：' + (e.message || e));
    }
  }
  async function testSession(id) {
    const s = state.sessions.find(x => x.id === id);
    const label = s ? (s.name || s.id) : id;
    try {
      const tr = await rpc('TestSession', id);
      if (tr && typeof tr.latencyMs === 'number') state.latency.set(id, tr.latencyMs);
      const ok = !!(tr && tr.ok);
      toast((ok ? '连接正常：' : '连接失败：') + label + (tr && tr.message ? ' · ' + tr.message : ''));
      await loadSessions({ silent: true });
      return tr;
    } catch (e) {
      toast('测试失败：' + (e.message || e));
      return null;
    }
  }
  async function deleteSessionById(id) {
    const s = state.sessions.find(x => x.id === id);
    if (!s) return;
    const ok = await askModal({
      title: '删除连接',
      desc: '删除会话「' + (s.name || s.id) + '」？关联隧道将一并停止。',
      input: false,
      okText: '删除',
      danger: true
    });
    if (!ok) return;
    try {
      await rpc('DeleteSession', id);
      toast('已删除连接：' + (s.name || s.id));
      state.cwdBySession.delete(id);
      state.termHist.delete(id);
      state.revBuf.delete(id);
      state.latency.delete(id);
      if (state.currentId === id) { state.currentId = null; state.filesLoadedFor = null; state.files = []; state.selFile = null; }
      closeConnModal();
      await loadSessions({ silent: true });
      await loadTunnels({ silent: true });
      scheduleTimelineRefresh();
    } catch (e) {
      toast('删除失败：' + (e.message || e));
    }
  }
  async function onEditSession() {
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (isStableShell(s)) { await deleteSessionById(s.id); return; }
    openConnModal(s);
  }

  /* ============================================================
   * 终端
   * ============================================================ */
  const inputEl = $('#cmdInput');
  let xterm = null;
  let xtermBoundSession = null;
  let xtermRenderedLen = 0;
  let xtermFontSize = 0;
  let xtermProbeEl = null;
  let xtermResizeTimer = null;
  let stableWriteChain = Promise.resolve();

  function stableWrite(sid, data) {
    if (!sid || data === '' || data == null) return stableWriteChain;
    stableWriteChain = stableWriteChain
      .then(() => {
        const cur = state.sessions.find(x => x.id === sid);
        if (!cur || cur.state !== 'online') return null;
        return rpc('WriteSession', sid, data);
      })
      .catch(e => {
        const msg = (e && e.message) ? e.message : String(e);
        const cur = state.sessions.find(x => x.id === sid);
        const stale = msg.indexOf('已断开') >= 0 || msg.indexOf('not found') >= 0 || msg.indexOf('no active connection') >= 0 || msg.indexOf('is closed') >= 0;
        if (cur && stale) {
          cur.state = 'offline';
          cur.updatedAt = Date.now();
          renderTree();
          renderHeader();
          renderExtensionPanel();
          const now = Date.now();
          if (!state.stableOfflineToastAt || now - state.stableOfflineToastAt > 1500) {
            state.stableOfflineToastAt = now;
            toast('发送失败：' + msg);
          }
          return;
        }
        toast('发送失败：' + msg);
      });
    return stableWriteChain;
  }
  function scheduleTermResize(sid, cols, rows) {
    clearTimeout(xtermResizeTimer);
    xtermResizeTimer = setTimeout(() => {
      const s = state.sessions.find(x => x.id === sid);
      if (!s || !isStableShell(s) || s.state !== 'online') return;
      rpc('ResizeSession', sid, cols, rows).catch(() => {});
    }, 160);
  }
  function xtermCellSize() {
    const fs = xtermFontSize || Math.max(11, Number(state.settings.terminalFontSize) || 13);
    if (!xtermProbeEl) {
      xtermProbeEl = document.createElement('span');
      xtermProbeEl.style.cssText = 'position:fixed;left:-9999px;top:-9999px;visibility:hidden;white-space:pre;font-family:"Cascadia Mono",Consolas,"JetBrains Mono",monospace;line-height:1.2;letter-spacing:0;';
      document.body.appendChild(xtermProbeEl);
    }
    xtermProbeEl.style.fontSize = fs + 'px';
    xtermProbeEl.textContent = 'MMMMMMMMMMMMMMMMMMMM';
    const r = xtermProbeEl.getBoundingClientRect();
    return { w: Math.max(1, r.width / 20), h: Math.max(1, r.height) };
  }
  function ensureXterm() {
    if (xterm) return xterm;
    if (!window.Terminal) return null;
    const el = $('#xterm');
    if (!el) return null;
    xtermFontSize = Math.max(11, Number(state.settings.terminalFontSize) || 13);
    xterm = new window.Terminal({
      cursorBlink: true,
      cursorStyle: 'block',
      fontFamily: '"Cascadia Mono", Consolas, "JetBrains Mono", monospace',
      fontSize: xtermFontSize,
      lineHeight: 1.2,
      letterSpacing: 0,
      scrollback: 5000,
      convertEol: false,
      allowTransparency: false,
      theme: {
        background: '#0e0d0b', foreground: '#e6ddcd', cursor: '#ef8a66', cursorAccent: '#0e0d0b',
        selectionBackground: 'rgba(239,106,69,.38)',
        black: '#1c1a16', red: '#ef8a66', green: '#8fcca3', yellow: '#e6c07a', blue: '#82b4dc',
        magenta: '#b3a6ff', cyan: '#7fd0ca', white: '#e6ddcd',
        brightBlack: '#8d8373', brightRed: '#f7a98e', brightGreen: '#a9e0bb', brightYellow: '#f0d294',
        brightBlue: '#a6cbe8', brightMagenta: '#c9beff', brightCyan: '#9de2dd', brightWhite: '#fff8f0'
      }
    });
    xterm.open(el);
    xterm.onData(data => {
      const s = currentSession();
      if (!s || !isStableShell(s)) return;
      if (s.state !== 'online') { toast(shellTypeInfo(s).label + ' 已断开'); return; }
      stableWrite(s.id, data);
    });
    xterm.onResize(({ cols, rows }) => {
      const s = currentSession();
      if (s && isStableShell(s) && xtermBoundSession === s.id) {
        scheduleTermResize(s.id, cols, rows);
      }
    });
    el.addEventListener('mouseup', () => {
      setTimeout(() => {
        if (!xterm) return;
        const sel = xterm.getSelection ? xterm.getSelection() : '';
        if (sel) copyText(sel, '已复制选中内容');
      }, 0);
    });
    return xterm;
  }
  function measureXtermCell() {
    try {
      const core = xterm && xterm._core;
      const d = core && core._renderService && core._renderService.dimensions;
      if (d && d.css && d.css.cell && d.css.cell.width > 1 && d.css.cell.height > 1) {
        return { w: d.css.cell.width, h: d.css.cell.height };
      }
    } catch (e) { /* ignore */ }
    try {
      const scr = $('#xterm') && $('#xterm').querySelector('.xterm-screen');
      if (scr && xterm && xterm.cols > 0 && xterm.rows > 0) {
        const r = scr.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) return { w: r.width / xterm.cols, h: r.height / xterm.rows };
      }
    } catch (e) { /* ignore */ }
    return xtermCellSize();
  }
  function fitXterm() {
    if (!xterm) return;
    const wrap = $('#xtermWrap');
    if (!wrap || wrap.hidden) return;
    const rect = wrap.getBoundingClientRect();
    if (rect.width < 40 || rect.height < 24) return;
    const cell = measureXtermCell();
    const cols = Math.max(20, Math.floor((rect.width - 2) / cell.w));
    const rows = Math.max(5, Math.floor((rect.height - 2) / cell.h));
    if (cols !== xterm.cols || rows !== xterm.rows) xterm.resize(cols, rows);
  }
  async function loadStableScreen(sid) {
    if (!sid || state.screenLoading.has(sid)) return;
    state.screenLoading.add(sid);
    try {
      const txt = await rpc('Screen', sid, 4000);
      if (!txt) return;
      const cur = state.revBuf.get(sid) || '';
      if (cur) return;
      state.revBuf.set(sid, txt);
      if (state.currentId === sid && xterm && xtermBoundSession === sid) {
        xterm.write(txt);
        xtermRenderedLen = txt.length;
      }
    } catch (e) { /* ignore */ } finally { state.screenLoading.delete(sid); }
  }
  function mountStableXterm(s) {
    const wrap = $('#xtermWrap');
    if (wrap) wrap.hidden = false;
    const term = $('#term');
    if (term) term.classList.add('xterm-active');
    const xt = ensureXterm();
    if (!xt) { toast('终端组件未加载'); return; }
    if (xtermBoundSession !== s.id) {
      xtermBoundSession = s.id;
      xt.reset();
      const buf = state.revBuf.get(s.id) || '';
      xtermRenderedLen = buf.length;
      if (buf) xt.write(buf);
      else loadStableScreen(s.id);
    } else {
      const buf = state.revBuf.get(s.id) || '';
      if (xtermRenderedLen > buf.length) {
        xtermRenderedLen = buf.length;
        xt.reset();
        if (buf) xt.write(buf);
      } else if (buf.length > xtermRenderedLen) {
        xt.write(buf.slice(xtermRenderedLen));
        xtermRenderedLen = buf.length;
      }
    }
    requestAnimationFrame(() => {
      fitXterm();
      if (state.page === 'work' && state.workView === 'term' && !preInputOpen()) {
        try { xt.focus(); } catch (e) { /* ignore */ }
      }
    });
  }
  function sendStableKey(e, s) {
    if (!s || s.state !== 'online') return;
    let data = '';
    const k = e.key;
    if (k === 'Enter') data = '\r';
    else if (k === 'Backspace') data = '\x7f';
    else if (k === 'Tab') data = '\t';
    else if (k === 'Escape') data = '\x1b';
    else if (k === 'ArrowUp') data = '\x1b[A';
    else if (k === 'ArrowDown') data = '\x1b[B';
    else if (k === 'ArrowRight') data = '\x1b[C';
    else if (k === 'ArrowLeft') data = '\x1b[D';
    else if (k === 'Home') data = '\x1b[H';
    else if (k === 'End') data = '\x1b[F';
    else if (k && k.length === 1) data = k;
    if (!data) return;
    e.preventDefault();
    if (xterm) { try { xterm.focus(); } catch (err) { /* ignore */ } }
    stableWrite(s.id, data);
  }

  function intentText(it) {
    if (!it) return '';
    const parts = [];
    if (it.hypothesis) parts.push('假设「' + it.hypothesis + '」');
    if (it.expected) parts.push('期望「' + it.expected + '」');
    if (it.criteria) parts.push('判据「' + it.criteria + '」');
    if (it.evidence) parts.push('证据 ' + it.evidence);
    return parts.join(' · ');
  }
  function intentLineEl(it) {
    const d = el('div', 'intent-line');
    const parts = [];
    if (it.hypothesis) parts.push('<b>假设</b> ' + esc(it.hypothesis));
    if (it.expected) parts.push('<b>期望</b> ' + esc(it.expected));
    if (it.criteria) parts.push('<b>判据</b> ' + esc(it.criteria));
    if (it.evidence) parts.push('<b>证据</b> ' + esc(it.evidence));
    d.innerHTML = parts.join('<span class="sep">·</span>');
    return d;
  }
  function blockOutput(b) {
    if (b.pending) return '执行中…';
    if (b.isErr && b.errText) return b.errText;
    const parts = [];
    if (b.stdout) parts.push(b.stdout);
    if (b.stderr) parts.push(b.stderr);
    return parts.join(b.stdout && b.stderr ? '\n' : '') || '(无输出)';
  }
  function blockEl(rec) {
    const blk = el('div', 'blk' + (rec.ai ? ' ai' : '') + (rec.isErr ? ' err' : ''));
    const head = el('div', 'blk-head');
    head.innerHTML = (rec.prompt || '') + '<span class="cmd">' + esc(rec.cmd || '') + '</span>' + (rec.ai ? '<span class="ai-badge">AI 接管</span>' : '');
    blk.appendChild(head);
    if (rec.ai && rec.intent) blk.appendChild(intentLineEl(rec.intent));
    blk.appendChild(el('pre', 'out', truncText(blockOutput(rec))));
    const meta = el('div', 'blk-meta');
    if (rec.pending) {
      meta.appendChild(el('span', '', '执行中…'));
    } else if (rec.isErr) {
      meta.appendChild(el('span', 'err-txt', '✗ 失败'));
    } else if (rec.exitCode === 0) {
      meta.appendChild(el('span', 'ok-txt', '✓ exit 0'));
    } else {
      meta.appendChild(el('span', 'err-txt', '✗ exit ' + rec.exitCode));
    }
    const dur = fmtDur(rec.durationMs);
    if (dur) meta.appendChild(el('span', '', dur));
    meta.appendChild(el('span', rec.ai ? 'ai-txt' : '', rec.ai ? '由 AI 发起' : '人工'));
    meta.appendChild(el('span', 'grow'));
    [['copy-out', '复制输出'], ['copy-cmd', '复制命令'], ['rerun', '重跑'], ['send-ai', '发给 AI']].forEach(p => {
      const b = el('button', 'btn-mini', p[1]);
      b.type = 'button';
      b.dataset.act = p[0];
      meta.appendChild(b);
    });
    blk.appendChild(meta);
    if (rec.ai && !rec.intent) blk.dataset.needIntent = '1';
    blk._rec = rec;
    rec._node = blk;
    return blk;
  }
  function addTermBlock(session, b) {
    if (!session) return null;
    const rec = Object.assign({ ts: Date.now(), stdout: '', stderr: '', exitCode: 0, durationMs: 0, ai: false, isErr: false }, b);
    const list = state.termHist.get(session.id) || [];
    list.push(rec);
    while (list.length > 40) list.shift();
    state.termHist.set(session.id, list);
    if (state.currentId === session.id) {
      const box = $('#termBlocks');
      box.appendChild(blockEl(rec));
      while (box.children.length > 40) box.removeChild(box.firstChild);
      const term = $('#term');
      term.scrollTop = term.scrollHeight;
      fillIntents();
    }
    return rec;
  }
  function replaceBlockDom(session, rec) {
    if (!session || state.currentId !== session.id) return;
    // 先记住旧节点：blockEl() 会把 rec._node 指向新节点
    const old = rec._node && rec._node.parentNode ? rec._node : null;
    const fresh = blockEl(rec);
    if (old) old.parentNode.replaceChild(fresh, old);
    const term = $('#term');
    term.scrollTop = term.scrollHeight;
    fillIntents();
  }
  function fillIntents() {
    $$('#termBlocks .blk.ai[data-need-intent]').forEach(node => {
      const rec = node._rec;
      if (!rec) return;
      const cmd = String(rec.cmd || '').trim();
      if (!cmd || cmd === '(ai)') return;
      const probe = cmd.slice(0, 48);
      const hit = (state.timeline || []).find(ev => ev.actor === 'ai' && ev.intent && intentText(ev.intent) && String(ev.summary || '').includes(probe));
      if (!hit) return;
      rec.intent = hit.intent;
      const head = node.querySelector('.blk-head');
      if (head && head.nextSibling) node.insertBefore(intentLineEl(hit.intent), head.nextSibling);
      else if (head) head.after(intentLineEl(hit.intent));
      node.removeAttribute('data-need-intent');
    });
  }
  function renderTerm() {
    const s = currentSession();
    const box = $('#termBlocks');
    const xwrap = $('#xtermWrap');
    const lp = $('#livePrompt');
    const live = $('#termLive').parentElement;
    const term = $('#term');
    if (!s) {
      $('#termLive').textContent = '未选择会话';
      live.classList.add('off');
      box.hidden = false; box.innerHTML = '';
      if (xwrap) xwrap.hidden = true;
      term.classList.remove('xterm-active');
      if (lp) { lp.hidden = false; lp.innerHTML = ''; }
      return;
    }
    if (isStableShell(s)) {
      $('#termLive').textContent = shellTypeInfo(s).label + ' · ' + (s.state === 'online' ? '在线' : '离线');
      live.classList.toggle('off', s.state !== 'online');
      box.innerHTML = '';
      box.hidden = true;
      if (lp) { lp.hidden = true; lp.innerHTML = ''; }
      mountStableXterm(s);
      return;
    }
    $('#termLive').textContent = shellTypeInfo(s).label;
    live.classList.remove('off');
    if (xwrap) xwrap.hidden = true;
    term.classList.remove('xterm-active');
    box.hidden = false;
    box.innerHTML = '';
    (state.termHist.get(s.id) || []).forEach(rec => box.appendChild(blockEl(rec)));
    if (lp) lp.hidden = false;
    renderLivePrompt();
    term.scrollTop = term.scrollHeight;
    fillIntents();
  }
  async function runCommand(cmd) {
    cmd = String(cmd == null ? '' : cmd).replace(/\s+$/, '');
    if (!cmd.trim()) return;
    const s = currentSession();
    if (!s) { toast('请先选择或新建连接'); return; }
    const prompt = promptHtml(s);
    if (isStableShell(s)) {
      rememberCmd(s, cmd);
      if (s.state !== 'online') { toast(shellTypeInfo(s).label + ' 已断开'); return; }
      try {
        // 稳定 Shell 的输入回显和输出都由远端 PTY 事件流带回，这里不再生成
        // 本地命令块，避免每条命令在终端顶部重复渲染一份冗余内容。
        await rpc('WriteSession', s.id, cmd + '\n');
      } catch (e) {
        toast('发送失败：' + (e.message || e));
      }
      return;
    }
    if (!isWebshell(s)) { toast('该会话类型不支持命令执行'); return; }
    rememberCmd(s, cmd);
    const key = s.id + '|' + cmd;
    state.selfExec.set(key, Date.now() + 6000);
    const rec = addTermBlock(s, { cmd, prompt, pending: true });
    try {
      const r = await rpc('Exec', s.id, cmd);
      rec.pending = false;
      rec.stdout = (r && r.stdout) || '';
      rec.stderr = (r && r.stderr) || '';
      rec.exitCode = (r && typeof r.exitCode === 'number') ? r.exitCode : 0;
      rec.durationMs = (r && r.durationMs) || 0;
      rec.blockId = (r && r.blockId) || '';
      replaceBlockDom(s, rec);
      scheduleTimelineRefresh();
    } catch (e) {
      rec.pending = false;
      rec.isErr = true;
      rec.exitCode = -1;
      rec.stdout = ''; rec.stderr = '';
      rec.errText = e.message || String(e);
      replaceBlockDom(s, rec);
      toast('执行失败：' + rec.errText);
      scheduleTimelineRefresh();
    }
  }
  function rememberCmd(s, cmd) {
    if (!s || !cmd) return;
    const list = state.cmdHist.get(s.id) || [];
    if (list[list.length - 1] !== cmd) list.push(cmd);
    while (list.length > 100) list.shift();
    state.cmdHist.set(s.id, list);
  }
  function cmdHistory(s) {
    if (!s) return [];
    const list = (state.cmdHist.get(s.id) || []).slice();
    (state.termHist.get(s.id) || []).forEach(r => {
      const c = String(r.cmd || '');
      if (c && list[list.length - 1] !== c) list.push(c);
    });
    return list;
  }
  function renderLivePrompt() {
    const lp = $('#livePrompt');
    if (!lp) return;
    const s = currentSession();
    if (!s) { lp.innerHTML = ''; return; }
    const line = state.termLine || '';
    lp.innerHTML = promptHtml(s) + '<span class="live-input">' + esc(line) + '</span><span class="cursor"></span>';
    const term = $('#term');
    if (term) term.scrollTop = term.scrollHeight;
  }
  function setTermLine(v) {
    state.termLine = String(v == null ? '' : v);
    renderLivePrompt();
  }
  function onTermKey(e) {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === 'Enter') { e.preventDefault(); sendTermLine(); return; }
    if (e.key === 'Backspace') { e.preventDefault(); setTermLine(Array.from(state.termLine || '').slice(0, -1).join('')); return; }
    if (e.key === 'ArrowUp') { e.preventDefault(); stepHistory(-1); return; }
    if (e.key === 'ArrowDown') { e.preventDefault(); stepHistory(1); return; }
    if (e.key === 'Escape') { if (state.termLine) { e.preventDefault(); setTermLine(''); } return; }
    if (e.key && e.key.length === 1) { e.preventDefault(); setTermLine((state.termLine || '') + e.key); }
  }
  function stepHistory(dir) {
    const s = currentSession();
    const list = cmdHistory(s);
    if (!list.length) return;
    if (typeof state.cmdIdx !== 'number' || state.cmdIdx < -1 || state.cmdIdx > list.length) state.cmdIdx = -1;
    if (state.cmdIdx === -1) state.cmdIdx = list.length;
    state.cmdIdx = Math.max(0, Math.min(list.length, state.cmdIdx + dir));
    if (state.cmdIdx >= list.length) { state.cmdIdx = -1; setTermLine(''); return; }
    setTermLine(list[state.cmdIdx]);
  }
  async function sendTermLine() {
    const cmd = String(state.termLine || '').replace(/\s+$/, '');
    if (!cmd.trim()) return;
    state.termLine = '';
    state.cmdIdx = -1;
    renderLivePrompt();
    if (!currentSession()) { toast('请先选择会话'); return; }
    await runCommand(cmd);
  }
  function preInputOpen() {
    const panel = $('#preInput');
    return !!panel && !panel.hidden;
  }
  function openPreInput(prefill) {
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    const panel = $('#preInput');
    if (!panel) return;
    if (!preInputOpen() && state.termLine) {
      if (prefill == null) prefill = state.termLine;
      state.termLine = '';
      renderLivePrompt();
    }
    if (prefill != null) inputEl.value = String(prefill);
    panel.hidden = false;
    const btn = $('#preInputBtn');
    if (btn) btn.classList.add('on');
    const view = $('#view-term');
    if (view) view.classList.add('preinput-open');
    autoGrow();
    setTimeout(() => {
      try {
        inputEl.focus();
        const n = inputEl.value.length;
        inputEl.setSelectionRange(n, n);
      } catch (e) { /* ignore */ }
    }, 0);
  }
  function closePreInput() {
    const panel = $('#preInput');
    if (!panel || panel.hidden) return;
    panel.hidden = true;
    const btn = $('#preInputBtn');
    if (btn) btn.classList.remove('on');
    const view = $('#view-term');
    if (view) view.classList.remove('preinput-open');
    if (document.activeElement === inputEl) inputEl.blur();
  }
  function submitInput() {
    const v = inputEl.value.replace(/\s+$/, '');
    if (!v.trim()) return;
    inputEl.value = '';
    autoGrow();
    closePreInput();
    runCommand(v);
  }
  function autoGrow() {
    if (!inputEl) return;
    inputEl.style.height = 'auto';
    const h = Math.min(inputEl.scrollHeight, 150);
    inputEl.style.height = h + 'px';
    inputEl.style.overflowY = inputEl.scrollHeight > 150 ? 'auto' : 'hidden';
  }
  function setInputValue(v) {
    openPreInput(v == null ? '' : v);
  }
  function onTermClick(e) {
    const btn = e.target.closest('[data-act]');
    if (!btn) {
      /* 点击终端空白或命令文本即进入终端输入态；选中文字时不抢焦点以便复制 */
      const sel = window.getSelection();
      if (sel && String(sel).length > 0) return;
      const ae = document.activeElement;
      if (ae && ae !== document.body && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName)) ae.blur();
      return;
    }
    const blk = btn.closest('.blk');
    if (!blk) return;
    const act = btn.dataset.act;
    const cmdEl = blk.querySelector('.cmd');
    const outEl = blk.querySelector('.out');
    const cmd = cmdEl ? cmdEl.textContent : '';
    const out = outEl ? outEl.textContent : '';
    const isAi = blk.classList.contains('ai');
    if (act === 'copy-out') copyText(out, '已复制输出');
    else if (act === 'copy-cmd') copyText(cmd, '已复制命令');
    else if (act === 'rerun') {
      if (!cmd) return;
      runCommand(cmd);
    } else if (act === 'send-ai') {
      if (!state.raw.enabled) { toast('AI 接管未开启，请先开启后再发送'); return; }
      const evidence = '[' + (isAi ? 'AI' : '人工') + '] ' + cmd + '\n' + out;
      copyText(evidence, '已复制证据块，可粘贴给 AI');
      feed('note', '证据块已加入 RAW 事件流（' + (isAi ? 'AI 命令' : '人工命令') + '）', true);
    }
  }
  function appendRev(sid, text) {
    if (!sid || !text) return;
    text = String(text);
    let buf = state.revBuf.get(sid) || '';
    buf += text;
    if (buf.length > 400000) buf = buf.slice(-300000);
    state.revBuf.set(sid, buf);
    if (state.currentId === sid && xterm && xtermBoundSession === sid) {
      const s = currentSession();
      if (s && isStableShell(s)) {
        xterm.write(text);
        xtermRenderedLen += text.length;
      }
    }
  }

  /* ============================================================
   * 粘贴确认
   * ============================================================ */
  const pasteModal = $('#pasteModal');
  let pasteRaw = '';
  function cleanPaste(text) {
    let stripped = 0;
    const clean = String(text || '').replace(/\r\n?/g, '\n').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, () => { stripped++; return ''; });
    return { clean, stripped };
  }
  function updatePasteMeta() {
    const rawText = $('#pasteInput').value;
    const { clean, stripped } = cleanPaste(rawText);
    pasteRaw = clean;
    const lines = clean.split('\n').filter(l => l.trim());
    $('#pasteSummary').textContent = lines.length ? '检测到 ' + lines.length + ' 行' : '';
    $('#pasteSummary').hidden = !lines.length;
    $('#pasteMeta').textContent = currentSession() ? '目标 ' + (currentSession().name || currentSession().id) : '';
  }
  async function openPasteModal() {
    pasteModal.hidden = false;
    let text = '';
    try {
      if (navigator.clipboard && navigator.clipboard.readText) text = await navigator.clipboard.readText();
    } catch (e) { text = ''; }
    $('#pasteInput').value = text || '';
    updatePasteMeta();
    setTimeout(() => $('#pasteInput').focus(), 0);
  }
  function closePasteModal() { pasteModal.hidden = true; }

  /* ============================================================
   * 文件（侧栏 + 文件页签）
   * ============================================================ */
  function xferPush(kind, name) {
    const id = ++state.xferSeq;
    state.xfers.unshift({ id, kind, name, state: 'running', detail: '', ts: Date.now() });
    while (state.xfers.length > 30) state.xfers.pop();
    renderXfers();
    return id;
  }
  function xferFinish(id, ok, detail) {
    const x = state.xfers.find(v => v.id === id);
    if (x) { x.state = ok ? 'ok' : 'err'; x.detail = detail || ''; }
    renderXfers();
  }
  function renderXfers() {
    const rows = $('#xferRows');
    if (!rows) return;
    rows.innerHTML = '';
    const running = state.xfers.filter(x => x.state === 'running').length;
    const ok = state.xfers.filter(x => x.state === 'ok').length;
    const err = state.xfers.filter(x => x.state === 'err').length;
    $('#xferHead').textContent = state.xfers.length ? (running + ' 进行中 · ' + ok + ' 已完成' + (err ? ' · ' + err + ' 失败' : '')) : '暂无传输';
    state.xfers.slice(0, 6).forEach(x => {
      const wrap = el('div');
      const top = el('div', 'q-top');
      const kindTxt = x.kind === 'upload' ? 'uploading' : x.kind === 'download' ? 'downloaded' : x.kind === 'write' ? 'written' : x.kind;
      top.appendChild(el('span', '', kindTxt));
      top.appendChild(el('span', 'qname', x.name || ''));
      top.appendChild(el('span', 'q-state', x.state === 'running' ? '进行中…' : (x.detail || (x.state === 'ok' ? '完成' : '失败'))));
      wrap.appendChild(top);
      const bar = el('div', 'qbar');
      const fill = el('div', 'qfill' + (x.state === 'ok' ? ' ok' : (x.state === 'err' ? ' err' : '')));
      bar.appendChild(fill);
      wrap.appendChild(bar);
      rows.appendChild(wrap);
    });
    const localRows = $('#localRows');
    if (localRows) {
      localRows.innerHTML = '';
      const recent = state.xfers.slice(0, 5);
      $('#localCount').textContent = String(recent.length);
      if (!recent.length) {
        localRows.appendChild(el('div', 'empty', '暂无本地操作'));
      } else {
        recent.forEach(x => {
          const row = el('div', 'lrow');
          row.innerHTML = ICO_FILE;
          row.appendChild(el('span', 'lname', x.name || ''));
          row.appendChild(el('span', 'lmeta' + (x.state === 'err' ? ' err' : ''), x.state === 'running' ? '…' : (x.state === 'ok' ? 'OK' : '失败')));
          localRows.appendChild(row);
        });
      }
    }
  }
  function renderCrumbs(container, path, kind) {
    container.innerHTML = '';
    path = String(path || '/');
    if (path === '.' || path === '') {
      container.appendChild(el('b', '', '.（当前目录）'));
      return;
    }
    const rel = !path.startsWith('/');
    const segs = path.split('/').filter(s => s && s !== '.');
    const rootBtn = el('button', '', rel ? '.' : '/');
    rootBtn.type = 'button';
    rootBtn.dataset.fsPath = rel ? '.' : '/';
    container.appendChild(rootBtn);
    let acc = '';
    segs.forEach((seg, i) => {
      acc = rel ? (acc ? acc + '/' + seg : seg) : (acc + '/' + seg);
      container.appendChild(el('span', 'sl', '/'));
      if (i === segs.length - 1) {
        container.appendChild(el('b', '', seg));
      } else {
        const b = el('button', '', seg);
        b.type = 'button';
        b.dataset.fsPath = acc;
        container.appendChild(b);
      }
    });
  }
  function entryPath(e, cwd) {
    let p = (e && e.path) ? String(e.path) : '';
    if (!p) p = joinPath(cwd, (e && e.name) || '');
    else if (cwd && cwd.startsWith('/') && !p.startsWith('/')) p = joinPath(cwd, p);
    return normPath(p);
  }
  function isDirEntry(e) { return e && (e.type === 'dir' || e.type === 'link'); }
  function loadFilesForCurrent(isSwitch, opts) {
    const s = currentSession();
    if (!s) { state.files = []; state.filesLoadedFor = null; state.filesErr = ''; renderFiles(); return; }
    if (!sessionHasFile(s)) {
      state.files = []; state.filesLoadedFor = s.id; state.filesErr = ''; state.filesLoading = false;
      renderFiles(); updateCounts();
      return;
    }
    opts = opts || {};
    const cwd = fileCwd(s);
    const token = ++filesReqSeq;
    state.filesLoading = true;
    state.filesErr = '';
    state.files = [];
    state.selFile = null;
    state.filesLoadedFor = s.id;
    renderFiles();
    updateCounts();
    rpc('ListFiles', s.id, cwd).then(list => {
      if (token !== filesReqSeq || state.currentId !== s.id) return;
      state.files = Array.isArray(list) ? list : [];
      state.filesLoading = false;
      renderFiles();
      updateCounts();
    }).catch(err => {
      if (token !== filesReqSeq || state.currentId !== s.id) return;
      if (cwd === '/var/www/html' && opts.fallbackDot) {
        state.cwdBySession.set(s.id, '.');
        state.filesLoading = false;
        renderHeader();
        renderTerm();
        loadFilesForCurrent(false, { fallbackDot: false });
        return;
      }
      state.filesErr = err.message || String(err);
      state.filesLoading = false;
      renderFiles();
    });
  }
  function refreshFiles() {
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (!sessionHasFile(s)) { renderFiles(); return; }
    state.filesLoadedFor = null;
    loadFilesForCurrent(false, { fallbackDot: false });
  }
  function navigateFiles(path) {
    const s = currentSession();
    if (!s) return;
    if (!sessionHasFile(s)) { renderFiles(); return; }
    state.cwdBySession.set(s.id, normPath(path));
    state.files = []; state.filesErr = ''; state.selFile = null; state.filesLoadedFor = null;
    state.filesLoading = true;
    renderHeader(); renderTerm(); renderFiles();
    loadFilesForCurrent(false, { fallbackDot: false });
  }
  function sideRow(e, idx, cwd) {
    const dir = isDirEntry(e);
    const row = el('div', 'trow');
    row.dataset.fsIdx = String(idx);
    row.title = entryPath(e, cwd);
    const tic = el('span', 'tic' + (dir ? ' dir' : ''));
    tic.innerHTML = dir ? ICO_DIR : ICO_FILE;
    row.appendChild(tic);
    row.appendChild(el('span', 'tnm', (e.name || '?') + (dir && e.type === 'dir' ? '/' : '')));
    if (e.type === 'link') row.appendChild(el('span', 'tbadge', 'LINK'));
    return row;
  }
  function upRow() {
    const row = el('div', 'trow');
    row.dataset.fsUp = '1';
    const tic = el('span', 'tic dir');
    tic.innerHTML = ICO_DIR;
    row.appendChild(tic);
    row.appendChild(el('span', 'tnm up', '..'));
    row.title = '上级目录';
    return row;
  }
  function fileRow(e, idx, cwd) {
    const dir = e.type === 'dir';
    const row = el('div', 'frow');
    row.dataset.fsIdx = String(idx);
    const full = entryPath(e, cwd);
    const nameCell = el('span', 'fname');
    const ico = el('span', '');
    ico.innerHTML = dir ? ICO_DIR : ICO_FILE;
    nameCell.appendChild(ico.firstChild);
    nameCell.appendChild(document.createTextNode(e.name || '?'));
    if (dir) nameCell.appendChild(el('span', 'tag', '目录'));
    if (e.type === 'link') nameCell.appendChild(el('span', 'tag violet', '链接'));
    row.appendChild(nameCell);
    row.appendChild(el('span', 'fmeta', dir ? '—' : fmtSize(e.size)));
    row.appendChild(el('span', 'fmeta', e.perm || '—'));
    row.appendChild(el('span', 'fmeta', e.modTime || '—'));
    const act = el('span', 'fact');
    if (dir) {
      const b = el('button', 'link', '打开'); b.type = 'button'; b.dataset.fileAct = 'open'; act.appendChild(b);
      const b3 = el('button', 'link danger', '删除'); b3.type = 'button'; b3.dataset.fileAct = 'delete'; act.appendChild(b3);
    } else {
      const b1 = el('button', 'link', '下载'); b1.type = 'button'; b1.dataset.fileAct = 'download';
      const b2 = el('button', 'link', '编辑'); b2.type = 'button'; b2.dataset.fileAct = 'edit';
      const b3 = el('button', 'link danger', '删除'); b3.type = 'button'; b3.dataset.fileAct = 'delete';
      act.appendChild(b1); act.appendChild(b2); act.appendChild(b3);
    }
    row.appendChild(act);
    row.title = full;
    return row;
  }
  function renderFiles() {
    const s = currentSession();
    const tree = $('#fsTree'), pathBox = $('#fsPath'), foot = $('#fsSel');
    const table = $('#filesTable'), crumbs = $('#filesCrumbs'), filesSel = $('#filesSel'), dl = $('#filesDownloadSel');
    tree.innerHTML = ''; pathBox.innerHTML = ''; foot.textContent = '—';
    dl.disabled = true;
    const filesView = $('#view-files');
    const upsell = $('#filesUpsell');
    const bridgeBanner = $('#xpBridgeBanner');
    const stableFileBanner = $('#xpStableFileBanner');
    const resetFileModes = () => {
      if (filesView) filesView.classList.remove('unsupported');
      if (upsell) { upsell.hidden = true; upsell.innerHTML = ''; }
      if (bridgeBanner) bridgeBanner.hidden = true;
      if (stableFileBanner) stableFileBanner.hidden = true;
    };
    if (!s) {
      resetFileModes();
      const msg = '<div class="empty"><b>未选择会话</b>从左侧会话树选择或新建连接</div>';
      tree.innerHTML = msg;
      table.innerHTML = msg;
      crumbs.innerHTML = '';
      filesSel.innerHTML = '<span class="faint">未选择文件</span>';
      renderXfers();
      return;
    }
    if (isStableShell(s)) {
      if (!stableFileSupported(s)) {
        resetFileModes();
        const msg = '<div class="empty">当前稳定 Shell 代理不支持文件管理，请重新生成稳定 Shell</div>';
        tree.innerHTML = msg;
        table.innerHTML = msg;
        crumbs.innerHTML = '';
        filesSel.innerHTML = '<span class="faint">—</span>';
        renderXfers();
        return;
      }
      if (!stableFileEnabled(s)) {
        resetFileModes();
        if (filesView) filesView.classList.add('unsupported');
        if (upsell) {
          upsell.hidden = false;
          upsell.innerHTML = '<div class="up-card"><div class="up-top"><div class="up-ico">' + EXT_ICON.layers + '</div><div style="min-width:0">'
            + '<div class="up-eyebrow">' + esc(shellTypeInfo(s).label) + '</div>'
            + '<h2>文件管理已关闭</h2>'
            + '<p>按需开启，减少文件请求对稳定连接的影响。</p>'
            + '</div></div>'
            + '<div class="up-actions" style="margin-top:16px">'
            + '<button class="btn primary" type="button" data-xp-act="stable-files-on">开启文件管理</button>'
            + '</div></div>';
        }
        tree.innerHTML = '<div class="side-upsell"><b>文件管理已关闭</b><span>开启后可管理目标文件</span>'
          + '<button class="btn primary sm" type="button" data-xp-act="stable-files-on">开启</button></div>';
        table.innerHTML = '';
        pathBox.innerHTML = '';
        crumbs.innerHTML = '';
        foot.textContent = '已关闭';
        filesSel.innerHTML = '<span class="faint">文件管理已关闭</span>';
        dl.disabled = true;
        renderXfers();
        return;
      }
    } else if (!isWebshell(s)) {
      resetFileModes();
      const msg = '<div class="empty">当前会话不支持文件管理</div>';
      tree.innerHTML = msg;
      table.innerHTML = msg;
      crumbs.innerHTML = '';
      filesSel.innerHTML = '<span class="faint">—</span>';
      renderXfers();
      return;
    } else if (!sessionHasFile(s)) {
      resetFileModes();
      if (filesView) filesView.classList.add('unsupported');
      if (bridgeBanner) bridgeBanner.hidden = true;
      if (upsell) { upsell.hidden = false; upsell.innerHTML = filesUpsellHtml(s); }
      tree.innerHTML = sideUpsellHtml(s);
      pathBox.innerHTML = '';
      crumbs.innerHTML = '';
      foot.textContent = '仅命令执行';
      filesSel.innerHTML = '<span class="faint">升级后可管理文件</span>';
      dl.disabled = true;
      renderXfers();
      return;
    }
    resetFileModes();
    if (bridgeBanner) bridgeBanner.hidden = !sessionHasBridge(s);
    if (stableFileBanner) stableFileBanner.hidden = !isStableShell(s);
    const cwd = fileCwd(s);
    renderCrumbs(pathBox, cwd, 'fs');
    renderCrumbs(crumbs, cwd, 'files');
    const loaded = state.filesLoadedFor === s.id;
    const loading = state.filesLoading || !loaded;
    if (loading) {
      tree.innerHTML = '<div class="empty">加载中…</div>';
      table.innerHTML = '<div class="empty">加载中…</div>';
    } else if (state.filesErr) {
      const msg = '<div class="empty err"><b>目录加载失败</b>' + esc(state.filesErr) + '</div>';
      tree.innerHTML = msg;
      table.innerHTML = msg;
    } else {
      if (cwd !== '/' && cwd !== '.') tree.appendChild(upRow());
      state.files.forEach((e, i) => tree.appendChild(sideRow(e, i, cwd)));
      if (!state.files.length && (cwd === '/' || cwd === '.')) tree.innerHTML = '<div class="empty">目录为空</div>';
      table.innerHTML = '';
      const head = el('div', 'frow head');
      ['名称', '大小', '权限', '修改时间', '操作'].forEach(t => head.appendChild(el('span', '', t)));
      table.appendChild(head);
      if (cwd !== '/' && cwd !== '.') {
        const r = el('div', 'frow');
        const nm = el('span', 'fname');
        const ico = el('span', ''); ico.innerHTML = ICO_DIR; nm.appendChild(ico.firstChild);
        nm.appendChild(document.createTextNode('..'));
        r.appendChild(nm);
        r.appendChild(el('span', 'fmeta', '上级目录'));
        r.appendChild(el('span', 'fmeta', '—'));
        r.appendChild(el('span', 'fmeta', '—'));
        const act = el('span', 'fact');
        const b = el('button', 'link', '打开'); b.type = 'button'; b.dataset.fileUp = '1';
        act.appendChild(b); r.appendChild(act);
        table.appendChild(r);
      }
      state.files.forEach((e, i) => table.appendChild(fileRow(e, i, cwd)));
      if (!state.files.length) {
        const d = el('div', 'empty');
        d.textContent = '目录为空';
        table.appendChild(d);
      }
    }
    updateFileSelection();
    renderXfers();
  }
  function updateFileSelection() {
    const sel = state.selFile;
    const s = currentSession();
    $$('[data-fs-idx]').forEach(n => {
      n.classList.toggle('sel', !!sel && Number(n.dataset.fsIdx) === sel.idx);
    });
    const foot = $('#fsSel'), filesSel = $('#filesSel'), dl = $('#filesDownloadSel');
    if (!s || !sessionHasFile(s) || !sel || !sel.entry) {
      foot.textContent = sessionHasFile(s) ? '未选择文件' : '—';
      filesSel.innerHTML = '<span class="faint">未选择文件</span>';
      dl.disabled = true;
      return;
    }
    const e = sel.entry;
    const dir = e.type === 'dir';
    const p = entryPath(e, fileCwd(s));
    const meta = (dir ? '目录' : fmtSize(e.size)) + (e.perm ? ' · ' + e.perm : '');
    foot.textContent = p + ' · ' + meta;
    filesSel.innerHTML = '<b>' + esc(p) + '</b><span>·</span><span>' + esc(meta) + '</span>' + (e.modTime ? '<span>·</span><span>' + esc(e.modTime) + '</span>' : '');
    dl.disabled = dir;
  }
  function selectFileIdx(idx) {
    if (!state.files[idx]) return;
    state.selFile = { idx, entry: state.files[idx] };
    updateFileSelection();
  }
  function openEntry(idx) {
    const e = state.files[idx];
    const s = currentSession();
    if (!e || !s) return;
    selectFileIdx(idx);
    const p = entryPath(e, fileCwd(s));
    if (isDirEntry(e)) navigateFiles(p);
    else editRemoteFile(e, p);
  }
  async function downloadRemoteFile(e, path) {
    const s = currentSession();
    if (!s) return;
    const name = e && e.name ? e.name : baseName(path);
    const xid = xferPush('download', path);
    try {
      const fc = await rpc('ReadFile', s.id, path);
      const bytes = fc && fc.base64 ? b64ToBytes(fc.content) : null;
      if (bytes) downloadBlob(name, new Blob([bytes], { type: 'application/octet-stream' }));
      else downloadBlob(name, new Blob([String((fc && fc.content) || '')], { type: 'text/plain;charset=utf-8' }));
      const size = (fc && typeof fc.size === 'number') ? fc.size : (bytes ? bytes.length : String((fc && fc.content) || '').length);
      xferFinish(xid, true, fmtSize(size) + (fc && fc.sha256 ? ' · SHA-256 ' + String(fc.sha256).slice(0, 8) + '…' : ''));
      toast('已下载 ' + name);
    } catch (err) {
      xferFinish(xid, false, err.message || '下载失败');
      toast('下载失败：' + (err.message || err));
    }
  }
  const editorModal = $('#editorModal');
  function openEditorModal(ctx) {
    editorCtx = ctx;
    $('#editorPath').textContent = ctx.path || '—';
    $('#editorText').value = ctx.content || '';
    $('#editorHint').textContent = ctx.hint || '';
    $('#editorHint').classList.remove('err');
    editorModal.hidden = false;
    setTimeout(() => $('#editorText').focus(), 0);
  }
  function closeEditorModal() { editorModal.hidden = true; editorCtx = null; }
  async function editRemoteFile(e, path) {
    const s = currentSession();
    if (!s) return;
    try {
      const fc = await rpc('ReadFile', s.id, path);
      if (fc && fc.base64) { toast('二进制文件不支持文本编辑，可选择下载'); return; }
      openEditorModal({
        path,
        content: (fc && fc.content) || '',
        hint: 'SHA-256 ' + String((fc && fc.sha256) || '').slice(0, 12) + '… · ' + fmtSize((fc && fc.size) || 0),
        onSave: async (text) => {
          await rpc('WriteFile', s.id, path, text, false);
          toast('已保存 ' + path);
          refreshFiles();
        }
      });
    } catch (err) {
      toast('读取文件失败：' + (err.message || err));
    }
  }
  async function deleteRemoteFile(e, path) {
    const s = currentSession();
    if (!s) return;
    const ok = await askModal({
      title: '删除文件',
      desc: (e && e.type === 'dir' ? '将递归删除目录：' : '将删除文件：') + path,
      input: false, okText: '删除', danger: true
    });
    if (!ok) return;
    const xid = xferPush('delete', path);
    try {
      await rpc('DeleteFile', s.id, path);
      xferFinish(xid, true, '已删除');
      toast('已删除 ' + path);
      refreshFiles();
    } catch (err) {
      xferFinish(xid, false, err.message || '删除失败');
      toast('删除失败：' + (err.message || err));
    }
  }
  async function mkdirRemote() {
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (!sessionHasFile(s)) { toast('当前会话未开启文件管理'); return; }
    const name = await askModal({ title: '新建文件夹', label: '文件夹名称（位于 ' + fileCwd(s) + '）', placeholder: 'uploads', value: '' });
    if (name === null || name === undefined) return;
    if (!name || /[\\/]/.test(name) || name === '.' || name === '..') { toast('名称无效（不能包含路径分隔符）'); return; }
    const path = joinPath(fileCwd(s), name);
    try {
      await rpc('Mkdir', s.id, path);
      toast('已创建目录 ' + path);
      refreshFiles();
    } catch (err) {
      toast('创建目录失败：' + (err.message || err));
    }
  }
  async function uploadFiles(files) {
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (!sessionHasFile(s)) { toast('当前会话未开启文件管理'); return; }
    if (!files || !files.length) return;
    const cwd = fileCwd(s);
    let okCount = 0, failCount = 0;
    for (const f of Array.from(files)) {
      if (f.size > 24 * 1024 * 1024) {
        const bad = xferPush('upload', f.name);
        xferFinish(bad, false, '文件超过 24 MB 上限');
        failCount++;
        continue;
      }
      const xid = xferPush('upload', joinPath(cwd, f.name));
      try {
        const b64 = await readFileB64(f);
        await rpc('WriteFile', s.id, joinPath(cwd, f.name), b64, true);
        xferFinish(xid, true, fmtSize(f.size) + ' · SHA-256 已写入');
        okCount++;
      } catch (err) {
        xferFinish(xid, false, err.message || '上传失败');
        failCount++;
      }
    }
    toast('上传完成：成功 ' + okCount + (failCount ? ' · 失败 ' + failCount : ''));
    refreshFiles();
  }
  function onFilesTableClick(e) {
    const s = currentSession();
    if (!s || !sessionHasFile(s)) return;
    const up = e.target.closest('[data-file-up]');
    if (up) { navigateFiles(parentPath(fileCwd(s))); return; }
    const act = e.target.closest('[data-file-act]');
    if (act) {
      const row = act.closest('[data-fs-idx]');
      if (!row) return;
      const idx = Number(row.dataset.fsIdx);
      const entry = state.files[idx];
      if (!entry) return;
      const p = entryPath(entry, fileCwd(s));
      if (act.dataset.fileAct === 'open') navigateFiles(p);
      else if (act.dataset.fileAct === 'download') downloadRemoteFile(entry, p);
      else if (act.dataset.fileAct === 'edit') editRemoteFile(entry, p);
      else if (act.dataset.fileAct === 'delete') deleteRemoteFile(entry, p);
      return;
    }
    const row = e.target.closest('[data-fs-idx]');
    if (row) selectFileIdx(Number(row.dataset.fsIdx));
  }
  function onFilesTableDbl(e) {
    const s = currentSession();
    if (!s || !sessionHasFile(s)) return;
    const row = e.target.closest('[data-fs-idx]');
    if (!row) return;
    openEntry(Number(row.dataset.fsIdx));
  }
  function onFsTreeClick(e) {
    const s = currentSession();
    if (!s || !sessionHasFile(s)) return;
    if (e.target.closest('[data-fs-up]')) { navigateFiles(parentPath(fileCwd(s))); return; }
    const row = e.target.closest('[data-fs-idx]');
    if (row) selectFileIdx(Number(row.dataset.fsIdx));
  }
  function onFsTreeDbl(e) {
    const s = currentSession();
    if (!s || !sessionHasFile(s)) return;
    const row = e.target.closest('[data-fs-idx]');
    if (row) openEntry(Number(row.dataset.fsIdx));
  }
  function onCrumbClick(e) {
    const b = e.target.closest('[data-fs-path]');
    if (!b) return;
    navigateFiles(b.dataset.fsPath);
  }

  /* ============================================================
   * 隧道
   * ============================================================ */
  function tunnelsForView() {
    const cur = state.currentId;
    return state.tunnels.filter(t => t.sessionId === cur || (t.kind === 'listen' && !t.sessionId));
  }
  function tunnelCard(t) {
    const card = el('div', 'tcard');
    const top = el('div', 'tc-top');
    top.appendChild(el('span', 'tc-kind', kindLabel(t.kind)));
    top.appendChild(el('span', 'tc-name', t.name || t.id));
    const st = tunStateInfo(t);
    top.appendChild(el('span', 'tag ' + st.cls, st.text));
    card.appendChild(top);
    let addr;
    if (t.kind === 'forward') addr = (t.listenAddr || '—') + ' → ' + (t.targetAddr || '—');
    else if (t.kind === 'socks5') addr = (t.listenAddr || '—') + (t.targetAddr ? ' → ' + t.targetAddr : '');
    else addr = t.listenAddr || '—';
    card.appendChild(el('div', 'tc-addr', addr));
    const sess = t.sessionId ? ((state.sessions.find(s => s.id === t.sessionId) || {}).name || t.sessionId) : '';
    let sub = t.kind === 'forward' ? '本地端口转发' : (t.kind === 'socks5' ? 'SOCKS5 代理' : '反向监听 · 等待回连');
    if (sess) sub += ' · 经 ' + sess;
    if (t.upstream) sub += ' · 上游 ' + t.upstream;
    if (!t.sessionId && t.kind !== 'listen') sub += ' · 未绑定会话';
    if (t.error) sub += ' · 错误：' + t.error;
    card.appendChild(el('div', 'tc-sub', sub));
    const pf = state.tunPreflight.get(t.id);
    if (pf) card.appendChild(el('div', 'tc-sub', '预检：' + (pf.ok ? '通过' : '失败') + (pf.message ? ' · ' + pf.message : '') + (pf.latencyMs ? ' · ' + pf.latencyMs + ' ms' : '')));
    const stats = el('div', 'tc-stats');
    const s1 = el('span'); s1.appendChild(document.createTextNode('连接 ')); s1.appendChild(el('b', '', String(t.connections || 0))); stats.appendChild(s1);
    const s2 = el('span'); s2.appendChild(document.createTextNode('端口 ')); s2.appendChild(el('b', '', t.listenAddr || '—')); stats.appendChild(s2);
    const s3 = el('span'); s3.appendChild(document.createTextNode('状态 ')); s3.appendChild(el('b', '', t.state === 'running' ? '运行中' : '已停止')); stats.appendChild(s3);
    card.appendChild(stats);
    const acts = el('div', 'tc-actions');
    const running = t.state === 'running';
    const defs = [['copy', '复制地址'], ['preflight', '预检'], [running ? 'stop' : 'start', running ? '停止' : '启动'], ['delete', '删除']];
    defs.forEach(d => {
      const b = el('button', 'btn sm' + (d[0] === 'delete' ? ' danger-text' : ''), d[1]);
      b.type = 'button';
      b.dataset.tunAct = d[0];
      b.dataset.tunId = t.id;
      acts.appendChild(b);
    });
    card.appendChild(acts);
    return card;
  }
  function renderTunnels() {
    const cur = currentSession();
    const list = tunnelsForView();
    $('#tabTunCount').textContent = String(list.length);
    $('#wvTunSess').textContent = cur ? (cur.name || cur.id) : '未选择会话';
    const grid = $('#tunnelGrid');
    grid.innerHTML = '';
    if (!list.length) {
      const e = el('div', 'empty');
      e.style.gridColumn = '1 / -1';
      e.innerHTML = '<b>本会话暂无隧道</b>';
      grid.appendChild(e);
    }
    list.forEach(t => grid.appendChild(tunnelCard(t)));
    const add = el('button', 'tcard add');
    add.type = 'button';
    add.id = 'tunnelAddCard';
    add.innerHTML = '+ 新建隧道<small>SOCKS5 · 端口转发 · 反向监听</small>';
    add.addEventListener('click', () => openTunModal());
    grid.appendChild(add);
    renderTree();
    updateCounts();
    // 目标页的隧道统计也依赖 tunnels
    if (state.page === 'targets' || state.page === 'work') renderTargets();
  }
  function tunnelReqFrom(t) {
    return { name: t.name || '', kind: t.kind || 'socks5', sessionId: t.sessionId || '', listenAddr: t.listenAddr || '', targetAddr: t.targetAddr || '', upstream: t.upstream || '' };
  }
  async function onTunnelGridClick(e) {
    const btn = e.target.closest('[data-tun-act]');
    if (!btn) return;
    const t = state.tunnels.find(x => x.id === btn.dataset.tunId);
    if (!t) return;
    const act = btn.dataset.tunAct;
    if (act === 'copy') {
      copyText(t.listenAddr || '', '已复制 ' + (t.listenAddr || ''));
      return;
    }
    if (act === 'preflight') {
      try {
        const tr = await rpc('PreflightTunnel', tunnelReqFrom(t));
        state.tunPreflight.set(t.id, tr || {});
        renderTunnels();
        toast((tr && tr.ok ? '预检通过：' : '预检失败：') + ((tr && tr.message) || '') + (tr && tr.latencyMs ? ' · ' + tr.latencyMs + ' ms' : ''));
      } catch (err) {
        toast('预检失败：' + (err.message || err));
      }
      return;
    }
    if (act === 'start') {
      try {
        await rpc('StartTunnel', t.id);
        toast('已启动隧道：' + (t.name || t.id));
      } catch (err) {
        toast('启动失败：' + (err.message || err));
      }
      loadTunnels({ silent: true });
      scheduleTimelineRefresh();
      return;
    }
    if (act === 'stop') {
      try {
        await rpc('StopTunnel', t.id);
        toast('已停止隧道：' + (t.name || t.id));
      } catch (err) {
        toast('停止失败：' + (err.message || err));
      }
      loadTunnels({ silent: true });
      scheduleTimelineRefresh();
      return;
    }
    if (act === 'delete') {
      const ok = await askModal({ title: '删除隧道', desc: '删除隧道「' + (t.name || t.id) + '」？', input: false, okText: '删除', danger: true });
      if (!ok) return;
      try {
        await rpc('DeleteTunnel', t.id);
        state.tunPreflight.delete(t.id);
        toast('已删除隧道：' + (t.name || t.id));
      } catch (err) {
        toast('删除失败：' + (err.message || err));
      }
      loadTunnels({ silent: true });
      scheduleTimelineRefresh();
    }
  }
  const tunModal = $('#tunModal');
  const TUN_DEFAULTS = { socks5: '127.0.0.1:1080', forward: '127.0.0.1:13306', listen: '0.0.0.0:4455' };
  function populateTunSessionSelect() {
    const sel = $('#tunSession');
    if (!sel) return;
    const prev = sel.value;
    sel.innerHTML = '';
    const none = el('option', '', '无（独立监听 / 不绑定）');
    none.value = '';
    sel.appendChild(none);
    state.sessions.forEach(s => {
      const o = el('option', '', (s.name || s.id) + ' (' + s.id + ')');
      o.value = s.id;
      sel.appendChild(o);
    });
    if (prev && Array.from(sel.options).some(o => o.value === prev)) sel.value = prev;
    else sel.value = state.currentId || '';
  }
  function syncTunKind(resetAddr) {
    const kind = $('#tunKind').value;
    if (resetAddr) $('#tunListen').value = TUN_DEFAULTS[kind] || '';
    $('#tunTarget').placeholder = kind === 'forward' ? '10.10.30.5:3306（必填）' : (kind === 'socks5' ? '10.10.30.0/24（可选：允许目标网段）' : '');
    $('#tunTarget').disabled = kind === 'listen';
    $('#tunHint').textContent = kind === 'socks5'
      ? '本机监听 → 经会话转发'
      : (kind === 'forward' ? '本机监听 → 目标地址' : '等待目标回连');
  }
  function openTunModal(kind) {
    $('#tunName').value = '';
    $('#tunKind').value = kind || 'socks5';
    $('#tunTarget').value = '';
    $('#tunUpstream').value = '';
    populateTunSessionSelect();
    if ($('#tunKind').value === 'listen') $('#tunSession').value = '';
    syncTunKind(true);
    $('#tunTestHint').textContent = '';
    tunModal.hidden = false;
    setTimeout(() => $('#tunName').focus(), 0);
  }
  function closeTunModal() { tunModal.hidden = true; }
  function tunFormReq() {
    return {
      name: $('#tunName').value.trim(),
      kind: $('#tunKind').value,
      sessionId: $('#tunSession').value || '',
      listenAddr: $('#tunListen').value.trim(),
      targetAddr: $('#tunKind').value === 'listen' ? '' : $('#tunTarget').value.trim(),
      upstream: $('#tunUpstream').value.trim()
    };
  }
  async function onTunPreflight() {
    const hint = $('#tunTestHint');
    hint.className = 'hint';
    hint.textContent = '预检中…';
    try {
      const tr = await rpc('PreflightTunnel', tunFormReq());
      const ok = !!(tr && tr.ok);
      hint.textContent = (ok ? '预检通过 · ' : '预检失败 · ') + ((tr && tr.message) || '') + (tr && tr.latencyMs ? ' · ' + tr.latencyMs + ' ms' : '');
      hint.className = 'hint' + (ok ? '' : ' err');
      toast((ok ? '预检通过：' : '预检失败：') + ((tr && tr.message) || ''));
    } catch (err) {
      hint.textContent = '预检失败：' + (err.message || err);
      hint.className = 'hint err';
      toast('预检失败：' + (err.message || err));
    }
  }
  async function onTunCreate() {
    const req = tunFormReq();
    const btn = $('#tunCreate');
    btn.disabled = true;
    try {
      const t = await rpc('CreateTunnel', req);
      closeTunModal();
      toast('已创建隧道：' + ((t && (t.name || t.id)) || req.name || req.kind));
      await loadTunnels({ silent: true });
      showPage('work');
      showWorkView('tunnels');
      if (t && t.id) {
        try {
          await rpc('StartTunnel', t.id);
          toast('隧道已启动：' + (t.listenAddr || ''));
        } catch (err) {
          toast('隧道已创建，但启动失败：' + (err.message || err));
        }
        await loadTunnels({ silent: true });
      }
      scheduleTimelineRefresh();
    } catch (err) {
      toast('创建隧道失败：' + (err.message || err));
    }
    btn.disabled = false;
  }

  /* ============================================================
   * 服务（Redis / MySQL / FTP / SSH / 通用）
   * ============================================================ */
  function isActiveSvc(sv) { return !!sv && state.activeSvcId === sv.id; }
  function activeService() { return state.services.find(s => s.id === state.activeSvcId) || null; }
  function svcSt(sv) {
    let o = svcStates.get(sv.id);
    if (!o) {
      o = {
        redisKeys: null, redisKey: null, redisReply: null,
        mysqlDbs: null, mysqlOpenDb: null, mysqlTables: {}, mysqlSelDb: '', mysqlSelTable: '', mysqlSql: '', mysqlResult: null, mysqlResultErr: '',
        ftpPath: '/', ftpEntries: null,
        sshOut: '尚未执行命令',
        out: ''
      };
      svcStates.set(sv.id, o);
    }
    return o;
  }
  function renderServicesList() {
    const list = $('#svcList');
    $$('.svc-item', list).forEach(x => x.remove());
    $$('.empty', list).forEach(x => x.remove());
    if (state.activeSvcId && !state.services.some(s => s.id === state.activeSvcId)) state.activeSvcId = null;
    if (!state.activeSvcId && state.services.length) state.activeSvcId = state.services[0].id;
    $('#svcCount').textContent = String(state.services.length);
    $('#tabSvcCount').textContent = String(state.services.length);
    state.services.forEach(sv => {
      const on = sv.id === state.activeSvcId;
      const btn = el('button', 'svc-item' + (on ? ' active' : ''));
      btn.type = 'button';
      btn.setAttribute('role', 'option');
      btn.setAttribute('aria-selected', String(on));
      btn.dataset.svcId = sv.id;
      btn.appendChild(el('span', 'svc-ico', svcIcon(sv)));
      const meta = el('span', 'svc-meta');
      meta.appendChild(el('span', 'svc-name', sv.name || sv.type));
      const tun = sv.tunnelId ? state.tunnels.find(t => t.id === sv.tunnelId) : null;
      meta.appendChild(el('span', 'svc-addr', (sv.host || '') + ':' + (sv.port || '') + (tun ? ' · 经 ' + kindLabel(tun.kind) + ' ' + (tun.listenAddr || '') : '')));
      btn.appendChild(meta);
      const st = svcStateInfo(sv);
      btn.appendChild(el('span', 'tag ' + st.cls, st.text));
      list.appendChild(btn);
    });
    if (!state.services.length) {
      const d = el('div', 'empty');
      d.innerHTML = '<b>暂无服务连接</b>';
      list.appendChild(d);
    }
  }
  function svcAddrLine(sv) {
    const tun = sv.tunnelId ? state.tunnels.find(t => t.id === sv.tunnelId) : null;
    return (sv.host || '') + ':' + (sv.port || '') + ' · ' + (tun ? '经 ' + kindLabel(tun.kind) + ' ' + (tun.listenAddr || '') : '直连');
  }
  function showActiveService() {
    const sv = activeService();
    $$('.svc-pane .svc-client').forEach(c => { c.hidden = true; });
    if (!sv) {
      $('#svcEmpty').hidden = false;
      $('#svcEmpty').innerHTML = state.services.length
        ? '<b>请选择左侧服务连接</b>'
        : '<b>暂无服务连接</b>';
      return;
    }
    $('#svcEmpty').hidden = true;
    const panelMap = { redis: 'svc-redis', mysql: 'svc-mysql', ftp: 'svc-ftp', ssh: 'svc-ssh' };
    const panelId = panelMap[sv.type] || 'svc-generic';
    const panel = $('#' + panelId);
    panel.hidden = false;
    const o = svcSt(sv);
    const st = svcStateInfo(sv);
    const addr = svcAddrLine(sv);
    if (panelId === 'svc-redis') {
      $('#redisAddr').textContent = addr;
      const stEl = $('#redisState'); stEl.textContent = st.text; stEl.className = 'tag ' + st.cls;
      if (!o.redisKeys) loadRedisKeys(sv);
      else renderRedis(sv);
    } else if (panelId === 'svc-mysql') {
      $('#mysqlAddr').textContent = addr;
      const stEl = $('#mysqlState'); stEl.textContent = st.text; stEl.className = 'tag ' + st.cls;
      $('#mysqlSql').value = o.mysqlSql || '';
      if (!o.mysqlDbs) loadMysqlDbs(sv);
      else { renderMysql(sv); }
    } else if (panelId === 'svc-ftp') {
      $('#ftpAddr').textContent = addr;
      const stEl = $('#ftpState'); stEl.textContent = st.text; stEl.className = 'tag ' + st.cls;
      if (!o.ftpEntries) loadFtp(sv, o.ftpPath || '/');
      else renderFtp(sv);
    } else if (panelId === 'svc-ssh') {
      $('#sshAddr').textContent = addr;
      const stEl = $('#sshState'); stEl.textContent = st.text; stEl.className = 'tag ' + st.cls;
      $('#sshOut').textContent = o.sshOut || '尚未执行命令';
    } else {
      $('#genSvcName').textContent = sv.name || sv.type;
      $('#genSvcAddr').textContent = addr;
      const stEl = $('#genSvcState'); stEl.textContent = st.text; stEl.className = 'tag ' + st.cls;
      $('#genSvcType').textContent = String(sv.type || '').toUpperCase() + ' · ' + (sv.auth || 'none') + (sv.username ? ' · ' + sv.username : '');
      const capsBox = $('#genSvcCaps'); capsBox.innerHTML = '';
      const caps = ['类型 ' + sv.type, '认证 ' + (sv.auth || 'none')];
      if (sv.tunnelId) caps.push('隧道 ' + sv.tunnelId);
      if (sv.database) caps.push('库 ' + sv.database);
      caps.forEach(c => capsBox.appendChild(el('span', 'tag', c)));
      const quick = $('#genSvcQuick'); quick.innerHTML = '';
      const ops = sv.type === 'memcached' ? [['version', 'version'], ['stats', 'stats']]
        : (sv.type === 'elasticsearch' ? [['health', 'health'], ['indices', 'indices']] : []);
      ops.forEach(op => {
        const b = el('button', 'btn sm', '调用 ' + op[1]); b.type = 'button'; b.dataset.genOp = op[0]; quick.appendChild(b);
      });
      $('#genSvcOut').textContent = o.out || '仅支持连通性测试';
    }
  }
  /* ---- Redis ---- */
  async function loadRedisKeys(sv) {
    const o = svcSt(sv);
    o.redisKeys = null;
    if (isActiveSvc(sv)) {
      $('#redisKeys').innerHTML = '<div class="svc-empty">加载中…</div>';
      $('#redisKeysInfo').textContent = '—';
    }
    try {
      const r = await rpc('CallService', sv.id, 'keys', { pattern: '*' });
      o.redisKeys = (r && r.data && Array.isArray(r.data.keys)) ? r.data.keys : [];
    } catch (e) {
      o.redisKeys = null;
      if (isActiveSvc(sv)) {
        $('#redisKeys').innerHTML = '<div class="svc-empty">加载失败：' + esc(e.message || e) + '</div>';
        $('#redisKeysInfo').textContent = '失败';
        toast('Redis keys 失败：' + (e.message || e));
      }
      return;
    }
    if (isActiveSvc(sv)) renderRedis(sv);
  }
  function renderRedis(sv) {
    const o = svcSt(sv);
    const box = $('#redisKeys');
    box.innerHTML = '';
    const keys = o.redisKeys || [];
    $('#redisKeysInfo').textContent = keys.length + ' keys';
    if (!keys.length) {
      box.innerHTML = '<div class="svc-empty">无匹配的键（pattern=*）</div>';
    } else {
      keys.slice(0, 500).forEach(k => {
        const b = el('button', 'srow redis' + (o.redisKey === k.key ? ' sel' : ''));
        b.type = 'button';
        b.dataset.rkey = k.key;
        b.appendChild(el('span', '', k.key));
        b.appendChild(el('span', 'dim', k.type || '—'));
        b.appendChild(el('span', 'dim', k.ttl !== undefined && k.ttl !== null ? String(k.ttl) : '—'));
        b.appendChild(el('span', 'dim', k.size ? fmtSize(k.size) : '—'));
        box.appendChild(b);
      });
    }
    if (o.redisReply !== null && o.redisReply !== undefined) {
      $('#rKeyTitle').textContent = 'redis> ' + (o.redisReply.cmd || '');
      $('#rKeyType').textContent = '';
      $('#rKeyTtl').textContent = '';
      $('#rKeyVal').textContent = truncText(String(o.redisReply.reply == null ? '' : o.redisReply.reply), 300000);
    } else if (o.redisKey) {
      $('#rKeyTitle').textContent = o.redisKey.key || o.redisKey;
      $('#rKeyType').textContent = o.redisKey.type || '';
      $('#rKeyTtl').textContent = o.redisKey.ttl !== undefined ? ('TTL ' + o.redisKey.ttl) : '';
      $('#rKeyVal').textContent = truncText(String(o.redisKey.value == null ? '' : o.redisKey.value), 300000);
    } else {
      $('#rKeyTitle').textContent = '—';
      $('#rKeyType').textContent = '';
      $('#rKeyTtl').textContent = '';
      $('#rKeyVal').textContent = '选择键查看值';
    }
  }
  async function selectRedisKey(sv, key) {
    const o = svcSt(sv);
    try {
      const r = await rpc('CallService', sv.id, 'get', { key });
      const d = (r && r.data) || {};
      o.redisReply = null;
      o.redisKey = { key: d.key || key, type: d.type || '', ttl: d.ttl, value: typeof d.value === 'string' ? d.value : JSON.stringify(d.value, null, 2) };
      if (isActiveSvc(sv)) renderRedis(sv);
    } catch (e) {
      toast('Redis get 失败：' + (e.message || e));
    }
  }
  async function runRedisCmd(sv) {
    const inp = $('#redisCmd');
    const v = inp.value.trim();
    if (!v) return;
    inp.value = '';
    const o = svcSt(sv);
    try {
      const r = await rpc('CallService', sv.id, 'cmd', { command: v });
      const d = (r && r.data) || {};
      o.redisKey = null;
      o.redisReply = { cmd: v, reply: d.reply !== undefined ? d.reply : JSON.stringify(d) };
      if (isActiveSvc(sv)) renderRedis(sv);
    } catch (e) {
      toast('Redis 命令失败：' + (e.message || e));
      o.redisKey = null;
      o.redisReply = { cmd: v, reply: '失败：' + (e.message || e) };
      if (isActiveSvc(sv)) renderRedis(sv);
    }
  }
  /* ---- MySQL ---- */
  async function loadMysqlDbs(sv) {
    const o = svcSt(sv);
    o.mysqlDbs = null;
    if (isActiveSvc(sv)) {
      $('#mysqlTree').innerHTML = '<div class="svc-empty">加载中…</div>';
      $('#mysqlDbInfo').textContent = '—';
    }
    try {
      const r = await rpc('CallService', sv.id, 'databases', {});
      o.mysqlDbs = (r && r.data && Array.isArray(r.data.databases)) ? r.data.databases : [];
    } catch (e) {
      o.mysqlDbs = null;
      if (isActiveSvc(sv)) {
        $('#mysqlTree').innerHTML = '<div class="svc-empty">加载失败：' + esc(e.message || e) + '</div>';
        $('#mysqlDbInfo').textContent = '失败';
        toast('MySQL databases 失败：' + (e.message || e));
      }
      return;
    }
    if (!isActiveSvc(sv)) return;
    renderMysql(sv);
    const dbs = o.mysqlDbs || [];
    const target = (o.mysqlOpenDb && dbs.includes(o.mysqlOpenDb)) ? o.mysqlOpenDb : ((sv.database && dbs.includes(sv.database)) ? sv.database : dbs[0]);
    if (target) {
      if (o.mysqlTables[target] === undefined) loadMysqlTables(sv, target);
      else { o.mysqlOpenDb = target; o.mysqlSelDb = target; renderMysql(sv); }
    }
  }
  async function loadMysqlTables(sv, db) {
    const o = svcSt(sv);
    o.mysqlOpenDb = db;
    o.mysqlSelDb = db;
    o.mysqlTables[db] = undefined;
    if (isActiveSvc(sv)) renderMysql(sv);
    try {
      const r = await rpc('CallService', sv.id, 'tables', { database: db });
      o.mysqlTables[db] = (r && r.data && Array.isArray(r.data.tables)) ? r.data.tables : [];
    } catch (e) {
      o.mysqlTables[db] = undefined;
      o.mysqlOpenDb = null;
      if (isActiveSvc(sv)) {
        toast('MySQL tables 失败：' + (e.message || e));
        renderMysql(sv);
      }
      return;
    }
    const tables = o.mysqlTables[db] || [];
    if (!o.mysqlSql && tables.length && !o.mysqlSelTable) {
      o.mysqlSelDb = db;
      o.mysqlSelTable = tables[0];
      o.mysqlSql = 'SELECT * FROM `' + db + '`.`' + tables[0] + '` LIMIT 100';
    }
    if (isActiveSvc(sv)) renderMysql(sv);
  }
  function renderMysql(sv) {
    const o = svcSt(sv);
    const sqlEl = $('#mysqlSql');
    if (sqlEl.value !== (o.mysqlSql || '')) sqlEl.value = o.mysqlSql || '';
    const tree = $('#mysqlTree');
    tree.innerHTML = '';
    const dbs = o.mysqlDbs || [];
    $('#mysqlDbInfo').textContent = dbs.length + ' 库' + (o.mysqlOpenDb ? ' · ' + o.mysqlOpenDb : '');
    if (!dbs.length) {
      tree.innerHTML = '<div class="svc-empty">无数据库</div>';
    } else {
      dbs.forEach(db => {
        const open = o.mysqlOpenDb === db;
        const b = el('button', 'vtree-row');
        b.type = 'button';
        b.dataset.db = db;
        b.appendChild(el('b', '', db));
        tree.appendChild(b);
        if (open) {
          const tables = o.mysqlTables[db];
          if (tables === undefined) {
            b.appendChild(el('span', 'dim', ' 加载中…'));
          } else if (!tables.length) {
            b.appendChild(el('span', 'dim', ' (无表)'));
          } else {
            tables.forEach(tb => {
              const sel = o.mysqlSelTable === tb && o.mysqlSelDb === db;
              const t = el('button', 'vtree-row ind' + (sel ? ' sel' : ''), tb);
              t.type = 'button';
              t.dataset.db = db;
              t.dataset.table = tb;
              tree.appendChild(t);
            });
          }
        }
      });
    }
    renderMysqlResult(sv);
  }
  function renderMysqlResult(sv) {
    const o = svcSt(sv);
    const box = $('#mysqlResult');
    box.innerHTML = '';
    if (o.mysqlResultErr) {
      box.innerHTML = '<div class="svc-empty">执行失败：' + esc(o.mysqlResultErr) + '</div>';
      return;
    }
    const res = o.mysqlResult;
    if (!res) {
      box.innerHTML = '<div class="svc-empty">选择表或输入 SQL 后执行</div>';
      return;
    }
    const d = (res && res.data) || {};
    const cols = Array.isArray(d.columns) ? d.columns : [];
    const rows = Array.isArray(d.rows) ? d.rows : [];
    if (cols.length) {
      const head = el('div', 'srow head mysql');
      cols.forEach(c => {
        const sp = el('span', '', String(c));
        sp.title = String(c);
        head.appendChild(sp);
      });
      box.appendChild(head);
      rows.slice(0, 500).forEach(r => {
        const row = el('div', 'srow mysql');
        (Array.isArray(r) ? r : []).forEach(v => {
          const sp = el('span', v === null || v === undefined ? 'dim' : '', v === null || v === undefined ? 'NULL' : String(v));
          sp.title = v === null || v === undefined ? 'NULL' : String(v);
          row.appendChild(sp);
        });
        box.appendChild(row);
      });
    }
    const dur = (res && typeof res.durationMs === 'number') ? res.durationMs : (typeof d.durationMs === 'number' ? d.durationMs : 0);
    const foot = el('div', 'svc-foot');
    let txt = (typeof d.rowCount === 'number' ? d.rowCount : rows.length) + ' rows';
    if (typeof d.affected === 'number' && d.affected > 0) txt += ' · affected ' + d.affected;
    if (dur) txt += ' · ' + (dur / 1000).toFixed(3) + ' s';
    if (res && res.message) txt += ' · ' + res.message;
    foot.textContent = txt;
    box.appendChild(foot);
  }
  async function runMysql(sv) {
    if (!sv) return;
    const o = svcSt(sv);
    const sql = $('#mysqlSql').value.trim();
    o.mysqlSql = $('#mysqlSql').value;
    if (!sql) { toast('请输入 SQL'); return; }
    const btn = $('#mysqlRun');
    btn.disabled = true;
    try {
      const r = await rpc('CallService', sv.id, 'query', { database: o.mysqlSelDb || o.mysqlOpenDb || '', sql });
      o.mysqlResult = r || {};
      o.mysqlResultErr = '';
      if (isActiveSvc(sv)) renderMysqlResult(sv);
    } catch (e) {
      o.mysqlResult = null;
      o.mysqlResultErr = e.message || String(e);
      if (isActiveSvc(sv)) renderMysqlResult(sv);
      toast('SQL 执行失败：' + (e.message || e));
    }
    btn.disabled = false;
    scheduleTimelineRefresh();
  }
  function selectMysqlTable(sv, db, table) {
    const o = svcSt(sv);
    o.mysqlSelDb = db;
    o.mysqlSelTable = table;
    const sql = 'SELECT * FROM `' + db + '`.`' + table + '` LIMIT 100';
    o.mysqlSql = sql;
    $('#mysqlSql').value = sql;
    renderMysql(sv);
  }
  /* ---- FTP ---- */
  async function loadFtp(sv, path, opts) {
    opts = opts || {};
    const o = svcSt(sv);
    if (path !== undefined) o.ftpPath = normPath(path);
    if (!o.ftpPath) o.ftpPath = '/';
    o.ftpEntries = null;
    if (isActiveSvc(sv)) renderFtp(sv);
    try {
      const r = await rpc('CallService', sv.id, 'ls', { path: o.ftpPath || '/' });
      const d = (r && r.data) || {};
      if (d.path) o.ftpPath = normPath(String(d.path));
      o.ftpEntries = Array.isArray(d.entries) ? d.entries : [];
      o.ftpErr = '';
    } catch (e) {
      o.ftpEntries = null;
      if (isActiveSvc(sv)) {
        $('#ftpPath').textContent = o.ftpPath || '/';
        $('#ftpInfo').textContent = '失败';
        $('#ftpRows').innerHTML = '<div class="svc-empty">加载失败：' + esc(e.message || e) + '</div>';
        toast('FTP ls 失败：' + (e.message || e));
      }
      return;
    }
    if (isActiveSvc(sv)) renderFtp(sv);
  }
  function renderFtp(sv) {
    const o = svcSt(sv);
    $('#ftpPath').textContent = o.ftpPath || '/';
    const box = $('#ftpRows');
    box.innerHTML = '';
    if (!o.ftpEntries) {
      $('#ftpInfo').textContent = '—';
      box.innerHTML = '<div class="svc-empty">加载中…</div>';
      return;
    }
    const entries = o.ftpEntries;
    $('#ftpInfo').textContent = entries.length + ' 项';
    if ((o.ftpPath || '/') !== '/') {
      const row = el('div', 'srow ftp');
      row.appendChild(el('span', 'dim', '..'));
      row.appendChild(el('span', 'dim', '—'));
      row.appendChild(el('span', 'dim', '—'));
      const act = el('span', 'act');
      const b = el('button', 'link', '上级'); b.type = 'button'; b.dataset.ftpAct = 'up'; b.dataset.path = parentPath(o.ftpPath || '/');
      act.appendChild(b); row.appendChild(act);
      box.appendChild(row);
    }
    if (!entries.length) {
      box.appendChild(el('div', 'svc-empty', '目录为空'));
      return;
    }
    entries.forEach(e => {
      const dir = e.type === 'dir';
      const p = e.path ? normPath(e.path) : normPath(joinPath(o.ftpPath || '/', e.name || ''));
      const row = el('div', 'srow ftp');
      row.appendChild(el('span', '', (e.name || '?') + (dir ? '/' : '')));
      row.appendChild(el('span', 'dim', dir ? '—' : fmtSize(e.size)));
      row.appendChild(el('span', 'dim', e.perm || (dir ? 'drwxr-xr-x' : '-rw-r--r--')));
      const act = el('span', 'act');
      if (dir) {
        const b = el('button', 'link', '打开'); b.type = 'button'; b.dataset.ftpAct = 'enter'; b.dataset.path = p; act.appendChild(b);
      } else {
        const b1 = el('button', 'link', '下载'); b1.type = 'button'; b1.dataset.ftpAct = 'download'; b1.dataset.path = p;
        const b2 = el('button', 'link', '编辑'); b2.type = 'button'; b2.dataset.ftpAct = 'edit'; b2.dataset.path = p;
        const b3 = el('button', 'link danger', '删除'); b3.type = 'button'; b3.dataset.ftpAct = 'delete'; b3.dataset.path = p;
        act.appendChild(b1); act.appendChild(b2); act.appendChild(b3);
      }
      row.appendChild(act);
      box.appendChild(row);
    });
  }
  async function ftpRead(sv, path) {
    const r = await rpc('CallService', sv.id, 'read', { path, maxBytes: 262144 });
    return (r && r.data) || {};
  }
  async function handleFtpAction(sv, act, path) {
    const o = svcSt(sv);
    if (act === 'up') { loadFtp(sv, path || parentPath(o.ftpPath || '/')); return; }
    if (act === 'enter') { loadFtp(sv, path); return; }
    if (act === 'download') {
      const name = baseName(path);
      const xid = xferPush('download', path);
      try {
        const d = await ftpRead(sv, path);
        if (d.base64) downloadBlob(name, new Blob([b64ToBytes(d.content)], { type: 'application/octet-stream' }));
        else downloadBlob(name, new Blob([String(d.content || '')], { type: 'text/plain;charset=utf-8' }));
        xferFinish(xid, true, fmtSize(d.size || 0));
        toast('已下载 ' + name);
      } catch (e) {
        xferFinish(xid, false, e.message || '下载失败');
        toast('FTP 读取失败：' + (e.message || e));
      }
      return;
    }
    if (act === 'edit') {
      try {
        const d = await ftpRead(sv, path);
        if (d.base64) { toast('二进制文件不支持文本编辑'); return; }
        openEditorModal({
          path,
          content: String(d.content || ''),
          hint: 'FTP · ' + fmtSize(d.size || 0) + (d.sha256 ? ' · SHA-256 ' + String(d.sha256).slice(0, 12) + '…' : ''),
          onSave: async (text) => {
            await rpc('CallService', sv.id, 'write', { path, content: text, base64: false });
            toast('已保存 ' + path);
            loadFtp(sv, o.ftpPath || '/');
          }
        });
      } catch (e) {
        toast('FTP 读取失败：' + (e.message || e));
      }
      return;
    }
    if (act === 'delete') {
      const ok = await askModal({ title: '删除 FTP 条目', desc: '删除「' + path + '」？', input: false, okText: '删除', danger: true });
      if (!ok) return;
      try {
        await rpc('CallService', sv.id, 'delete', { path });
        toast('已删除 ' + path);
        loadFtp(sv, o.ftpPath || '/');
      } catch (e) {
        toast('FTP 删除失败：' + (e.message || e));
      }
    }
  }
  async function ftpMkdir(sv) {
    const o = svcSt(sv);
    const name = await askModal({ title: '新建 FTP 目录', label: '目录名称（位于 ' + (o.ftpPath || '/') + '）', placeholder: 'backup', value: '' });
    if (name === null || name === undefined) return;
    if (!name || /[\\/]/.test(name) || name === '.' || name === '..') { toast('名称无效（不能包含路径分隔符）'); return; }
    const path = normPath(joinPath(o.ftpPath || '/', name));
    try {
      await rpc('CallService', sv.id, 'mkdir', { path });
      toast('已创建目录 ' + path);
      loadFtp(sv, o.ftpPath || '/');
    } catch (e) {
      toast('FTP 新建目录失败：' + (e.message || e));
    }
  }
  async function ftpUpload(sv, file) {
    if (!sv || !file) return;
    const o = svcSt(sv);
    if (file.size > 24 * 1024 * 1024) { toast('文件超过 24 MB 上限'); return; }
    const path = normPath(joinPath(o.ftpPath || '/', file.name));
    const xid = xferPush('upload', path);
    try {
      const b64 = await readFileB64(file);
      await rpc('CallService', sv.id, 'write', { path, content: b64, base64: true });
      xferFinish(xid, true, fmtSize(file.size));
      toast('已上传 ' + path);
      loadFtp(sv, o.ftpPath || '/');
    } catch (e) {
      xferFinish(xid, false, e.message || '上传失败');
      toast('FTP 上传失败：' + (e.message || e));
    }
  }
  /* ---- SSH ---- */
  function renderSsh(sv) {
    const o = svcSt(sv);
    const out = $('#sshOut');
    out.textContent = truncText(o.sshOut || '尚未执行命令', 150000);
    out.scrollTop = out.scrollHeight;
  }
  function sshAppend(sv, text) {
    const o = svcSt(sv);
    o.sshOut = (o.sshOut === '尚未执行命令' ? '' : (o.sshOut || '')) + text;
    if (o.sshOut.length > 150000) o.sshOut = '…（已截断早期输出）\n' + o.sshOut.slice(-120000);
    if (isActiveSvc(sv)) renderSsh(sv);
  }
  async function runSsh(sv) {
    if (!sv) return;
    const inp = $('#sshCmd');
    const cmd = inp.value.trim();
    if (!cmd) return;
    inp.value = '';
    sshAppend(sv, '$ ' + cmd + '\n');
    try {
      const r = await rpc('CallService', sv.id, 'exec', { command: cmd });
      const d = (r && r.data) || {};
      let out = '';
      if (d.stdout) out += String(d.stdout);
      if (d.stderr) out += (out && !out.endsWith('\n') ? '\n' : '') + String(d.stderr);
      if (!out) out = '(无输出)';
      if (!out.endsWith('\n')) out += '\n';
      out += '[exit ' + (d.exitCode !== undefined ? d.exitCode : 0) + (r && r.durationMs ? ' · ' + r.durationMs + ' ms' : '') + ']\n';
      sshAppend(sv, out);
    } catch (e) {
      sshAppend(sv, '执行失败：' + (e.message || e) + '\n');
      toast('SSH exec 失败：' + (e.message || e));
    }
    scheduleTimelineRefresh();
  }
  async function sshPing(sv) {
    try {
      const r = await rpc('CallService', sv.id, 'ping', {});
      const msg = (r && r.data && r.data.message) || 'ok';
      sshAppend(sv, '[ping] ' + msg + (r && r.durationMs ? ' · ' + r.durationMs + ' ms' : '') + '\n');
      toast('SSH ping：' + msg);
    } catch (e) {
      toast('SSH ping 失败：' + (e.message || e));
    }
  }
  /* ---- 通用服务 ---- */
  async function runGenericOp(sv, op) {
    const o = svcSt(sv);
    try {
      const r = await rpc('CallService', sv.id, op, {});
      const d = (r && r.data) || {};
      o.out = truncText(JSON.stringify(d, null, 2), 150000);
      toast('已调用 ' + sv.type + ' · ' + op);
    } catch (e) {
      o.out = '调用失败：' + (e.message || e);
      toast((sv.type || '服务') + ' · ' + op + ' 失败：' + (e.message || e));
    }
    if (isActiveSvc(sv)) showActiveService();
    scheduleTimelineRefresh();
  }
  async function svcAct(sv, act) {
    const o = svcSt(sv);
    if (act === 'copy') { copyText((sv.host || '') + ':' + (sv.port || ''), '已复制连接串 ' + (sv.host || '') + ':' + (sv.port || '')); return; }
    if (sv.type === 'redis' && act === 'refresh') { o.redisKeys = null; loadRedisKeys(sv); return; }
    if (sv.type === 'mysql' && act === 'refresh') { o.mysqlDbs = null; o.mysqlOpenDb = null; o.mysqlTables = {}; loadMysqlDbs(sv); return; }
    if (sv.type === 'ftp') {
      if (act === 'refresh') { loadFtp(sv, o.ftpPath || '/'); return; }
      if (act === 'mkdir') { ftpMkdir(sv); return; }
      if (act === 'upload') { ftpUploadTarget = sv.id; $('#ftpFileInput').click(); return; }
    }
    if (sv.type === 'ssh' && act === 'ping') { sshPing(sv); return; }
  }
  let ftpUploadTarget = '';
  async function testService(sv) {
    if (!sv) return;
    try {
      const tr = await rpc('TestService', sv.id);
      const ok = !!(tr && tr.ok);
      toast((ok ? '连接成功：' : '连接失败：') + (sv.name || sv.type) + (tr && tr.message ? ' · ' + tr.message : ''));
      await loadServices({ silent: true });
    } catch (e) {
      toast('测试失败：' + (e.message || e));
    }
    scheduleTimelineRefresh();
  }
  async function deleteService(sv) {
    if (!sv) return;
    const ok = await askModal({ title: '删除服务连接', desc: '删除服务连接「' + (sv.name || sv.type) + '」？', input: false, okText: '删除', danger: true });
    if (!ok) return;
    try {
      await rpc('DeleteService', sv.id);
      svcStates.delete(sv.id);
      if (state.activeSvcId === sv.id) state.activeSvcId = null;
      toast('已删除服务连接：' + (sv.name || sv.type));
      await loadServices({ silent: true });
      scheduleTimelineRefresh();
    } catch (e) {
      toast('删除服务失败：' + (e.message || e));
    }
  }
  function onSvcPaneClick(e) {
    const sv = activeService();
    if (!sv) return;
    const del = e.target.closest('[data-svc-del]');
    if (del) { deleteService(sv); return; }
    const test = e.target.closest('[data-svc-test]');
    if (test) { testService(sv); return; }
    const actBtn = e.target.closest('[data-svc-act]');
    if (actBtn) { svcAct(sv, actBtn.dataset.svcAct); return; }
    const rk = e.target.closest('#redisKeys [data-rkey]');
    if (rk) { selectRedisKey(sv, rk.dataset.rkey); return; }
    const dbBtn = e.target.closest('#mysqlTree [data-db]');
    if (dbBtn) {
      if (dbBtn.dataset.table) selectMysqlTable(sv, dbBtn.dataset.db, dbBtn.dataset.table);
      else loadMysqlTables(sv, dbBtn.dataset.db);
      return;
    }
    const genOp = e.target.closest('#genSvcQuick [data-gen-op]');
    if (genOp) { runGenericOp(sv, genOp.dataset.genOp); return; }
    const ftpBtn = e.target.closest('#ftpRows [data-ftp-act]');
    if (ftpBtn) { handleFtpAction(sv, ftpBtn.dataset.ftpAct, ftpBtn.dataset.path); return; }
  }
  /* ---- 新建服务连接弹窗 ---- */
  const svcModal = $('#svcModal');
  function syncSvcAuth() {
    const v = $('#svcAuth').value;
    $('#svcCredRow').hidden = v === 'none';
    $('#svcCredLabel').textContent = v === 'key' ? '密钥 / 私钥' : (v === 'hash' ? '用户名 : Hash' : '用户名 / 密码');
    $('#svcPass').placeholder = v === 'key' ? '私钥内容' : (v === 'hash' ? 'Hash' : '密码');
  }
  function populateSvcTunnelSelect() {
    const sel = $('#svcTunnel');
    if (!sel) return;
    const prev = sel.value;
    sel.innerHTML = '';
    const none = el('option', '', '直连'); none.value = '';
    sel.appendChild(none);
    state.tunnels.forEach(t => {
      const o = el('option', '', kindLabel(t.kind) + ' · ' + (t.name || t.id) + ' · ' + (t.listenAddr || '') + ' [' + (t.state || 'stopped') + ']');
      o.value = t.id;
      sel.appendChild(o);
    });
    if (prev && Array.from(sel.options).some(o => o.value === prev)) sel.value = prev;
  }
  function openSvcModal() {
    $('#svcName').value = '';
    $('#svcType').value = 'redis';
    $('#svcAuth').value = 'pass';
    $('#svcHost').value = '';
    $('#svcPort').value = '6379';
    $('#svcDb').value = '';
    $('#svcUser').value = '';
    $('#svcPass').value = '';
    $('#svcModalHint').textContent = '';
    populateSvcTunnelSelect();
    $('#svcTunnel').value = '';
    syncSvcAuth();
    svcModal.hidden = false;
    setTimeout(() => $('#svcHost').focus(), 0);
  }
  function closeSvcModal() { svcModal.hidden = true; }
  function defaultPortOf(type) {
    const opt = Array.from($('#svcType').options).find(o => o.value === type);
    const p = opt && opt.dataset.port ? parseInt(opt.dataset.port, 10) : 0;
    return isNaN(p) ? 0 : p;
  }
  async function saveService(testAfter) {
    const type = $('#svcType').value;
    const typeLabel = $('#svcType').selectedOptions[0] ? $('#svcType').selectedOptions[0].textContent : type;
    const host = $('#svcHost').value.trim();
    const portRaw = $('#svcPort').value.trim();
    const port = portRaw ? parseInt(portRaw, 10) : defaultPortOf(type);
    if (!host) { toast('请填写目标地址'); $('#svcHost').focus(); return; }
    if (!port || isNaN(port) || port <= 0 || port > 65535) { toast('端口无效'); $('#svcPort').focus(); return; }
    const authSel = $('#svcAuth').value;
    const auth = authSel === 'pass' ? 'password' : authSel;
    const name = $('#svcName').value.trim() || (typeLabel + ' · ' + host);
    const conn = {
      name, type, host, port, auth,
      username: authSel === 'none' ? '' : $('#svcUser').value.trim(),
      password: (authSel === 'pass' || authSel === 'hash') ? $('#svcPass').value : '',
      key: authSel === 'key' ? $('#svcPass').value : '',
      database: $('#svcDb').value.trim(),
      tunnelId: $('#svcTunnel').value || ''
    };
    const btn = $('#svcConnect');
    btn.disabled = true;
    try {
      const saved = await rpc('SaveService', conn);
      const id = (saved && saved.id) || '';
      state.activeSvcId = id || state.activeSvcId;
      closeSvcModal();
      toast('已保存服务连接：' + (saved && saved.name ? saved.name : name));
      await loadServices({ silent: true });
      if (id && state.services.some(s => s.id === id)) {
        state.activeSvcId = id;
        renderServicesList();
        showActiveService();
      }
      showPage('work');
      showWorkView('services');
      if (testAfter && id) await testService(state.services.find(s => s.id === id));
      scheduleTimelineRefresh();
    } catch (e) {
      toast('保存服务失败：' + (e.message || e));
    }
    btn.disabled = false;
  }

  /* ============================================================
   * WebShell 生成器
   * ============================================================ */
  const genModal = $('#genModal');
  const GEN_TYPE_LABEL = { mini: '一句话小马', logos: 'Logos 专用 Shell', full: '功能木马' };
  function genReq() {
    return {
      lang: 'php',
      kind: state.gen.kind,
      param: ($('#genParam').value || '').trim(),
      password: $('#genKey').value || '',
      encode: $('#genEnc').value || 'raw',
      comments: $('#genComment').checked,
      minify: $('#genShort').checked
    };
  }
  function scheduleGen() {
    clearTimeout(state.gen.timer);
    state.gen.timer = setTimeout(runGen, 150);
  }
  async function runGen() {
    const my = ++state.gen.seq;
    const req = genReq();
    state.gen.loading = true;
    try {
      const r = await rpc('GenerateShell', req);
      if (my !== state.gen.seq) return;
      state.gen.loading = false;
      state.gen.code = (r && r.code) || '';
      state.gen.filename = (r && r.filename) || '';
      state.gen.size = (r && typeof r.size === 'number') ? r.size : new TextEncoder().encode(state.gen.code).length;
      state.gen.sha = (r && r.sha256) || '';
      state.gen.warnings = (r && Array.isArray(r.warnings)) ? r.warnings : [];
      state.gen.err = '';
    } catch (e) {
      if (my !== state.gen.seq) return;
      state.gen.loading = false;
      state.gen.code = ''; state.gen.filename = ''; state.gen.size = 0; state.gen.sha = ''; state.gen.warnings = [];
      state.gen.err = e.message || String(e);
    }
    renderGen();
  }
  function renderGen() {
    const g = state.gen;
    $('#genBadge').textContent = 'PHP · ' + (GEN_TYPE_LABEL[g.kind] || g.kind);
    $('#genFile').textContent = g.filename || (g.err ? '—' : (g.loading ? '生成中…' : '—'));
    $('#genSize').textContent = g.size ? (g.size < 1024 ? g.size + ' B' : (g.size / 1024).toFixed(1) + ' KB') : '0 B';
    const codeEl = $('#genCode');
    if (g.err) codeEl.textContent = '';
    else if (g.code) codeEl.textContent = g.code;
    else codeEl.textContent = g.loading ? '生成中…' : '';
    codeEl.scrollTop = 0;
    const chips = [];
    chips.push('<span class="gen-chip">PHP</span>');
    chips.push('<span class="gen-chip">' + esc(GEN_TYPE_LABEL[g.kind] || g.kind) + '</span>');
    if (g.kind === 'mini') {
      chips.push('<span class="gen-chip ok">参数 [' + esc(($('#genParam').value || '').trim() || 'lgs') + ']</span>');
      chips.push('<span class="gen-chip">' + esc({ raw: '原始', base64: 'Base64', obf: '变量混淆' }[$('#genEnc').value] || '') + '</span>');
    } else if (g.kind === 'logos') {
      chips.push('<span class="gen-chip vio">AES-256-GCM</span>');
      chips.push('<span class="gen-chip">SHA-256 key</span>');
      chips.push('<span class="gen-chip ok">exec · file.* · tunnel.* · svc.*</span>');
    } else {
      chips.push('<span class="gen-chip vio">session 登录</span>');
      chips.push('<span class="gen-chip ok">cmd · ls · get · put · tunnel</span>');
    }
    if (g.sha) chips.push('<span class="gen-chip">SHA-256 ' + esc(String(g.sha).slice(0, 12)) + '…</span>');
    (g.warnings || []).forEach(w => chips.push('<span class="gen-chip warn">' + esc(w) + '</span>'));
    if (g.err) chips.push('<span class="gen-chip err">生成失败：' + esc(g.err) + '</span>');
    $('#genFoot').innerHTML = chips.join('');
    const has = !!g.code && !g.err;
    $('#genCopy').disabled = !has;
    $('#genDownload').disabled = !has;
    $('#genDeploy').disabled = !has;
  }
  function openGenModal() {
    genModal.hidden = false;
    renderGen();
    runGen();
  }
  function closeGenModal() { clearTimeout(state.gen.timer); genModal.hidden = true; }
  function genKeyRandom() {
    let s = '';
    for (let i = 0; i < 8; i++) s += Math.floor(Math.random() * 16).toString(16);
    $('#genKey').value = 'Logos_' + s;
    scheduleGen();
  }
  async function genDeploy() {
    const g = state.gen;
    if (!g.code || g.err) { toast('暂无可写入的代码'); return; }
    const s = currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (!isWebshell(s)) { toast('反向 Shell 不支持写入文件'); return; }
    const path = joinPath(sessionCwd(s), g.filename || 'shell.php');
    const xid = xferPush('write', path);
    try {
      await rpc('WriteFile', s.id, path, utf8B64(g.code), true);
      xferFinish(xid, true, fmtSize(g.size) + ' · 已写入');
      toast('已写入 ' + path);
      closeGenModal();
      if (state.currentId === s.id) refreshFiles();
      scheduleTimelineRefresh();
    } catch (e) {
      xferFinish(xid, false, e.message || '写入失败');
      toast('写入失败：' + (e.message || e));
    }
  }

  /* ============================================================
   * 时间线
   * ============================================================ */
  function actorLabel(a) { return a === 'ai' ? 'AI' : (a === 'human' ? '人工' : (a === 'plugin' ? '插件' : (a === 'system' ? '系统' : (a || '—')))); }
  function actorCls(a) { return a === 'ai' ? 'ai' : (a === 'human' ? 'human' : (a === 'plugin' ? 'plugin' : '')); }
  function renderTimeline() {
    $$('#tlChips .tchip').forEach(c => {
      const f = c.dataset.filter || '';
      c.classList.toggle('active', f === (state.tlFilter || ''));
      const k = f || 'all';
      const span = c.querySelector('[data-cnt]');
      if (span) span.textContent = String(state.tlCounts[k] || 0);
    });
    const box = $('#tlRows');
    box.innerHTML = '';
    const list = state.timeline || [];
    $('#tlCount').textContent = list.length + ' 条';
    $('#sbAudit').textContent = '审计 ' + (state.tlCounts.all || list.length) + ' 条';
    if (!list.length) {
      box.innerHTML = '<div class="dt-empty">暂无审计记录</div>';
      return;
    }
    list.forEach(ev => {
      const row = el('div', 'dt-row tl-grid');
      row.appendChild(el('span', 'cell-muted', fmtClock(ev.ts)));
      const act = el('span');
      act.appendChild(el('span', 'actor ' + actorCls(ev.actor), actorLabel(ev.actor)));
      row.appendChild(act);
      row.appendChild(el('span', 'cell-muted', ev.session || '—'));
      const sum = el('span', 'tl-sum');
      sum.appendChild(el('span', 'mono', ev.action || ''));
      sum.appendChild(document.createTextNode(' ' + (ev.summary || '')));
      const it = intentText(ev.intent);
      if (it) sum.appendChild(el('span', 'tl-intent', it));
      row.appendChild(sum);
      row.appendChild(el('span', ev.ok ? 'res-ok' : 'res-err', ev.ok ? '✓' : '✗'));
      box.appendChild(row);
    });
  }
  function exportTimelineMd() {
    const list = state.timeline || [];
    if (!list.length) { toast('暂无可导出的记录'); return; }
    const lines = ['# Logos 时间线', '', '| 时间 | 来源 | 会话 | 动作 | 摘要 | 结果 |', '|---|---|---|---|---|---|'];
    list.slice().reverse().forEach(ev => {
      const cells = [fmtClock(ev.ts), actorLabel(ev.actor), ev.session || '—', ev.action || '', ev.summary || '', ev.ok ? 'OK' : 'ERR'];
      lines.push('| ' + cells.map(c => String(c).replace(/\|/g, '\\|').replace(/\r?\n/g, ' ')).join(' | ') + ' |');
    });
    downloadBlob('logos-timeline.md', new Blob([lines.join('\n') + '\n'], { type: 'text/markdown;charset=utf-8' }));
    toast('已导出 logos-timeline.md（' + list.length + ' 条）');
  }

  /* ============================================================
   * 插件
   * ============================================================ */
  function renderPlugins() {
    const grid = $('#plugGrid');
    grid.innerHTML = '';
    if (!state.plugins.length) {
      const d = el('div', 'empty');
      d.style.gridColumn = '1 / -1';
      d.innerHTML = '<b>暂无插件</b>';
      grid.appendChild(d);
      return;
    }
    state.plugins.forEach(p => {
      const card = el('div', 'pcard');
      const top = el('div', 'pc-top');
      top.appendChild(el('span', 'pc-name', p.name || p.id));
      top.appendChild(el('span', 'pc-ver', (p.id || '') + ' · v' + (p.version || '0')));
      const sw = el('button', 'switch' + (p.enabled ? ' on' : ''));
      sw.type = 'button';
      sw.setAttribute('aria-pressed', String(!!p.enabled));
      sw.dataset.plugToggle = p.id;
      sw.title = p.enabled ? '点击停用' : '点击启用';
      sw.setAttribute('aria-label', (p.enabled ? '停用 ' : '启用 ') + (p.name || p.id));
      top.appendChild(sw);
      card.appendChild(top);
      const desc = el('p', 'pc-desc' + (p.status === 'error' ? ' err' : ''), p.description || (p.status === 'error' ? '清单解析失败或运行时不可用' : '（无描述）'));
      card.appendChild(desc);
      const tags = el('div', 'pc-perms');
      if (p.runtime) tags.appendChild(el('span', 'tag', 'runtime ' + p.runtime));
      if (p.status) tags.appendChild(el('span', 'tag ' + (p.status === 'ready' ? 'ok' : (p.status === 'error' ? 'err' : '')), p.status));
      (p.capabilities || []).forEach(c => tags.appendChild(el('span', 'tag', c)));
      (p.actions || []).forEach(a => tags.appendChild(el('span', 'tag violet', 'action ' + a)));
      card.appendChild(tags);
      const acts = el('div', 'pc-actions');
      const list = (p.actions && p.actions.length) ? p.actions : [];
      if (!list.length) acts.appendChild(el('span', 'faint', '未声明 actions'));
      list.forEach(a => {
        const b = el('button', 'btn sm', '运行 ' + a);
        b.type = 'button';
        b.dataset.plugRun = p.id;
        b.dataset.plugAction = a;
        acts.appendChild(b);
      });
      card.appendChild(acts);
      const res = el('pre', 'pc-result');
      res.id = 'plugRes-' + p.id;
      const cached = state.plugResult.get(p.id);
      if (cached) res.textContent = cached;
      card.appendChild(res);
      const foot = el('div', 'pc-foot');
      foot.appendChild(el('span', 'pc-path', p.path || ('data/plugins/' + p.id)));
      foot.appendChild(el('span', 'grow'));
      foot.appendChild(el('span', '', p.enabled ? '已启用' : '已停用'));
      card.appendChild(foot);
      grid.appendChild(card);
    });
  }
  async function onPlugGridClick(e) {
    const sw = e.target.closest('[data-plug-toggle]');
    if (sw) {
      const p = state.plugins.find(x => x.id === sw.dataset.plugToggle);
      if (!p) return;
      sw.disabled = true;
      try {
        await rpc('SetPluginEnabled', p.id, !p.enabled);
        toast((!p.enabled ? '已启用：' : '已停用：') + (p.name || p.id));
        await loadPlugins({ silent: true });
        scheduleTimelineRefresh();
      } catch (err) {
        sw.disabled = false;
        toast('切换插件失败：' + (err.message || err));
      }
      return;
    }
    const btn = e.target.closest('[data-plug-run]');
    if (btn) {
      const id = btn.dataset.plugRun;
      const action = btn.dataset.plugAction;
      const old = btn.textContent;
      btn.disabled = true;
      btn.textContent = '运行中…';
      let text;
      try {
        const r = await rpc('InvokePlugin', id, action, {});
        const ok = !!(r && r.ok);
        const parts = [];
        if (r && r.output) parts.push(String(r.output));
        if (r && r.data && Object.keys(r.data).length) parts.push(JSON.stringify(r.data, null, 2));
        if (!ok) parts.unshift('失败：' + ((r && r.error) || (r && r.output) || 'unknown'));
        text = truncText(parts.join('\n') || (ok ? '(无输出)' : '失败'), 30000);
        toast('插件 ' + id + ' · ' + action + (ok ? ' 完成' : ' 失败'));
      } catch (err) {
        text = '调用失败：' + (err.message || err);
        toast('插件调用失败：' + (err.message || err));
      }
      btn.disabled = false;
      btn.textContent = old;
      state.plugResult.set(id, text);
      const pre = $('#plugRes-' + id);
      if (pre) pre.textContent = text;
      scheduleTimelineRefresh();
    }
  }

  /* ============================================================
   * 目标页 / 资产
   * ============================================================ */
  function renderTargets() {
    const online = state.sessions.filter(s => s.state === 'online');
    $('#statOnline').textContent = String(online.length);
    $('#statOnlineD').textContent = online.length ? online.map(s => s.name || s.id).join(' · ') : '暂无在线会话';
    const running = state.tunnels.filter(t => t.state === 'running');
    const listeners = state.tunnels.filter(t => t.kind === 'listen');
    $('#statTunnel').textContent = running.length + ' · ' + listeners.length;
    $('#statTunnelD').textContent = state.tunnels.length ? state.tunnels.map(t => kindLabel(t.kind) + ' ' + shortAddr(t.listenAddr)).join(' · ') : '暂无隧道';
    $('#tgtCount').textContent = state.sessions.length + ' 条';
    const rows = $('#tgtRows');
    rows.innerHTML = '';
    if (!state.sessions.length) {
      rows.innerHTML = '<div class="dt-empty">暂无会话，点击右上角「+ 新建连接」</div>';
    } else {
      state.sessions.forEach(s => {
        const st = stateInfo(s);
        const row = el('div', 'dt-row tgt-grid');
        const nameCell = el('span', 'cell-mono tgt-name');
        nameCell.appendChild(el('span', 'dot ' + st.dot));
        nameCell.appendChild(el('span', '', s.name || s.id));
        nameCell.title = s.name || s.id;
        row.appendChild(nameCell);
        const addr = urlDisplay(s);
        const addrCell = el('span', 'cell-muted tgt-cap', addr);
        addrCell.title = addr;
        row.appendChild(addrCell);
        const langCell = el('span');
        { const sti = shellTypeInfo(s); langCell.appendChild(el('span', 'tag ' + (sti.key === 'webshell' ? 'shell-ws' : (sti.key === 'reverse' ? 'shell-rev' : (sti.key === 'bind' ? 'shell-bind' : 'lang'))), sti.label)); }
        row.appendChild(langCell);
        const stCell = el('span');
        stCell.appendChild(el('span', 'tag ' + st.cls, st.text));
        row.appendChild(stCell);
        const caps = (s.capabilities || []).join(' · ') || '—';
        const cCell = el('span', 'cell-muted tgt-cap', caps);
        cCell.title = caps;
        row.appendChild(cCell);
        const lat = state.latency.get(s.id);
        row.appendChild(el('span', 'cell-muted', lat !== undefined ? lat + ' ms' : '—'));
        const opCell = el('span');
        const b = el('button', 'link', '打开');
        b.type = 'button';
        b.dataset.openSession = s.id;
        opCell.appendChild(b);
        row.appendChild(opCell);
        rows.appendChild(row);
      });
    }
    renderAssets();
  }
  function renderAssets() {
    const box = $('#assetList');
    if (!box) return;
    box.innerHTML = '';
    const items = [];
    state.sessions.forEach(s => {
      const st = stateInfo(s);
      const h = hostOf(s.url);
      const nm = (!isStableShell(s) && h !== '—') ? (h + ' · ' + (s.name || s.id)) : (s.name || s.id);
      items.push({
        name: nm,
        meta: (isStableShell(s) ? shellTypeInfo(s).label : 'WebShell · ' + String(s.lang || 'shell').toUpperCase() + (s.payload ? ' · ' + s.payload : '')) + (s.group ? ' · ' + s.group : ''),
        state: st
      });
    });
    state.services.forEach(sv => {
      const tun = sv.tunnelId ? state.tunnels.find(t => t.id === sv.tunnelId) : null;
      items.push({
        name: (sv.host || '') + ':' + (sv.port || ''),
        meta: sv.type + (sv.name ? ' · ' + sv.name : '') + (tun ? ' · 经 ' + kindLabel(tun.kind) + ' ' + (tun.listenAddr || '') : ''),
        state: svcStateInfo(sv)
      });
    });
    $('#assetCount').textContent = items.length + ' 个节点';
    if (!items.length) {
      box.innerHTML = '<div class="dt-empty">暂无会话与服务资产</div>';
      return;
    }
    items.forEach(it => {
      const row = el('div', 'asset');
      row.appendChild(el('span', 'an', it.name));
      row.appendChild(el('span', 'am', it.meta));
      row.appendChild(el('span', 'tag ' + (it.state.cls || ''), it.state.text));
      box.appendChild(row);
    });
  }

  /* ============================================================
   * 通用输入 / 确认弹窗
   * ============================================================ */
  function askModal(opts) {
    return new Promise(resolve => {
      const m = $('#askModal');
      const input = $('#askInput');
      const field = $('#askField');
      const desc = $('#askDesc');
      const ok = $('#askOk');
      const cancel = $('#askCancel');
      const x = $('[data-ask-cancel]', m);
      $('#askTitle').textContent = opts.title || '确认';
      if (opts.desc) { desc.hidden = false; desc.textContent = opts.desc; } else desc.hidden = true;
      const isInput = opts.input !== false;
      const suggBox = $('#askSugg');
      const suggList = $('#askSuggestList');
      let renderSugg = () => {};
      if (isInput) {
        field.hidden = false;
        $('#askLabel').textContent = opts.label || '';
        input.value = opts.value || '';
        input.placeholder = opts.placeholder || '';
        const suggestions = (Array.isArray(opts.suggestions) ? opts.suggestions : [])
          .map(x => String(x == null ? '' : x).trim()).filter(Boolean);
        const uniq = Array.from(new Set(suggestions));
        if (uniq.length && suggBox) {
          suggList.innerHTML = uniq.map(g => '<option value="' + esc(g) + '"></option>').join('');
          input.setAttribute('list', 'askSuggestList');
          renderSugg = () => {
            const cur = input.value.trim().toLowerCase();
            const match = uniq.filter(g => g.toLowerCase() !== cur && (!cur || g.toLowerCase().includes(cur)));
            if (!match.length) { suggBox.hidden = true; suggBox.innerHTML = ''; return; }
            suggBox.hidden = false;
            suggBox.innerHTML = '<span class="ask-sugg-t">已有分组</span>' + match
              .map(g => '<button type="button" class="ask-chip" data-ask-sugg="' + esc(g) + '">' + esc(g) + '</button>').join('');
          };
          renderSugg();
        } else {
          input.removeAttribute('list');
          if (suggList) suggList.innerHTML = '';
          if (suggBox) { suggBox.hidden = true; suggBox.innerHTML = ''; }
        }
      } else {
        field.hidden = true;
        input.removeAttribute('list');
        if (suggList) suggList.innerHTML = '';
        if (suggBox) { suggBox.hidden = true; suggBox.innerHTML = ''; }
      }
      ok.textContent = opts.okText || '确定';
      ok.className = 'btn primary sm' + (opts.danger ? ' danger' : '');
      m.hidden = false;
      setTimeout(() => { if (isInput) { input.focus(); input.select(); } else ok.focus(); }, 0);
      let done = false;
      function onSuggClick(e) {
        const chip = e.target.closest('[data-ask-sugg]');
        if (!chip) return;
        e.preventDefault();
        input.value = chip.getAttribute('data-ask-sugg') || '';
        input.focus();
        if (renderSugg) renderSugg();
      }
      function onInputForSugg() { if (renderSugg) renderSugg(); }
      function cleanup() {
        ok.removeEventListener('click', onOk);
        cancel.removeEventListener('click', onCancel);
        x.removeEventListener('click', onCancel);
        m.removeEventListener('keydown', onKey);
        m.removeEventListener('mousedown', onBackdrop);
        input.removeEventListener('input', onInputForSugg);
        if (suggBox) suggBox.removeEventListener('mousedown', onSuggClick);
      }
      function finish(val) {
        if (done) return;
        done = true;
        m.hidden = true;
        cleanup();
        resolve(val);
      }
      function onOk() { finish(isInput ? input.value.trim() : true); }
      function onCancel() { finish(isInput ? null : false); }
      function onKey(e) {
        if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); e.stopPropagation(); onOk(); }
        else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onCancel(); }
      }
      function onBackdrop(e) { if (e.target === m) onCancel(); }
      input.addEventListener('input', onInputForSugg);
      if (suggBox) suggBox.addEventListener('mousedown', onSuggClick);
      ok.addEventListener('click', onOk);
      cancel.addEventListener('click', onCancel);
      x.addEventListener('click', onCancel);
      m.addEventListener('keydown', onKey);
      m.addEventListener('mousedown', onBackdrop);
    });
  }

  /* ============================================================
   * 事件订阅与处理
   * ============================================================ */
  function subscribeEvents() {
    const handler = evt => handleEvent(evt);
    if (window.runtime && typeof window.runtime.EventsOn === 'function') {
      try { window.runtime.EventsOn('logos:event', handler); return; } catch (e) { /* fallthrough */ }
    }
    try {
      const es = new EventSource('/api/events');
      es.onmessage = e => {
        try { handler(JSON.parse(e.data)); } catch (err) { /* ignore malformed */ }
      };
    } catch (e) { /* ignore */ }
  }
  function handleTerminalExec(evt) {
    const d = evt.data || {};
    const sid = d.sessionId || evt.session || '';
    if (!sid) return;
    const isAi = !!d.ai;
    const cmd = String(d.command != null ? d.command : '').trim();
    if (!isAi) {
      const key = sid + '|' + cmd;
      const until = state.selfExec.get(key);
      if (until) {
        if (Date.now() <= until) { state.selfExec.delete(key); return; }
        state.selfExec.delete(key);
      }
    }
    const s = state.sessions.find(x => x.id === sid);
    if (!s) return;
    if (isAi && state.currentId !== sid) selectSession(sid);
    const exitCode = (typeof d.exitCode === 'number') ? d.exitCode : (evt.ok === false ? -1 : 0);
    const dur = d.durationMs || 0;
    const ts = evt.ts || Date.now();
    if (d.error || evt.ok === false) {
      addTermBlock(s, {
        cmd: cmd || '(ai)',
        prompt: promptHtml(s),
        exitCode: -1,
        durationMs: dur,
        ai: isAi,
        isErr: true,
        errText: String(d.error || evt.text || '执行失败'),
        ts
      });
      return;
    }
    const stdout = (typeof d.stdout === 'string')
      ? d.stdout
      : (evt.text || (exitCode === 0 ? 'exit 0' : 'exit ' + exitCode));
    const stderr = (typeof d.stderr === 'string') ? d.stderr : '';
    addTermBlock(s, {
      cmd: cmd || '(ai)',
      prompt: promptHtml(s),
      stdout,
      stderr,
      exitCode,
      durationMs: dur,
      ai: isAi,
      ts
    });
  }
  function handleEvent(evt) {
    if (!evt || typeof evt !== 'object') return;
    const kind = evt.kind || '';
    if (kind === 'raw') {
      const detail = evt.text || (evt.action ? '' : '');
      feed(evt.action || 'raw', detail, evt.ok !== false);
      scheduleRawLogRefresh();
      scheduleTimelineRefresh();
    } else if (kind === 'terminal') {
      if (evt.action === 'output') {
        const d = evt.data || {};
        appendRev(d.sessionId || evt.session || '', d.output || '');
      } else if (evt.action === 'exec') {
        handleTerminalExec(evt);
      }
      scheduleTimelineRefresh();
    } else if (kind === 'reverse' || kind === 'bind') {
      const label = kind === 'bind' ? '正向 Shell' : '反向 Shell';
      if (evt.action === 'connected') toast(label + (kind === 'bind' ? ' 已连接：' : ' 已回连：') + (evt.text || ''));
      else if (evt.action === 'disconnected' && evt.text) toast(evt.text);
      scheduleSessionsRefresh();
      scheduleTunnelsRefresh();
      scheduleTimelineRefresh();
    } else if (kind === 'session') {
      if (evt.action === 'upgrade-step') {
        handleUpgradeStepEvent(evt);
        return;
      }
      if (evt.action === 'stable-step') {
        handleStableStepEvent(evt);
        return;
      }
      if (evt.action === 'stabilize') {
        scheduleSessionsRefresh();
        scheduleTunnelsRefresh();
        scheduleTimelineRefresh();
        return;
      }
      scheduleSessionsRefresh();
      scheduleTimelineRefresh();
    } else if (kind === 'tunnel') {
      scheduleTunnelsRefresh();
      scheduleTimelineRefresh();
    } else if (kind === 'audit') {
      scheduleTimelineRefresh();
      schedulePluginsRefresh();
    } else if (kind === 'settings') {
      /* 设置由本端保存，无需处理 */
    } else if (kind === 'update') {
      const d = evt.data || {};
      const phase = d.phase || '';
      state.update.phase = phase;
      state.update.msg = evt.text || '';
      state.update.pct = Number(d.pct) || 0;
      if (phase === 'error') {
        state.update.applying = false;
        toast('更新失败：' + (evt.text || ''));
      } else if (phase === 'restart' || phase === 'done') {
        toast(evt.text || '更新完成，正在重启');
      } else {
        state.update.applying = true;
      }
      renderUpdateUI();
    } else if (kind === 'toast') {
      if (evt.text) toast(evt.text);
    } else {
      scheduleTimelineRefresh();
    }
  }

  /* ============================================================
   * 运行时窗口按钮（仅 Wails 桌面显示）
   * ============================================================ */
  function initRuntimeChrome() {
    const rt = window.runtime;
    const wc = $('#winControls');
    if (rt && typeof rt === 'object') {
      wc.hidden = false;
      const call = fn => {
        try {
          if (typeof rt[fn] === 'function') rt[fn]();
        } catch (e) { toast('窗口操作失败：' + (e.message || e)); }
      };
      $('#winMin').addEventListener('click', () => call('WindowMinimise'));
      $('#winMax').addEventListener('click', () => call('WindowToggleMaximise'));
      $('#winClose').addEventListener('click', () => call('Quit'));
      const topbar = $('.topbar');
      if (topbar) topbar.addEventListener('dblclick', e => {
        if (e.target.closest('button,input,select,textarea,a')) return;
        call('WindowToggleMaximise');
      });
    } else {
      wc.hidden = true;
    }
  }

  /* ============================================================
   * 启动
   * ============================================================ */
  function applyBootstrap(b) {
    b = b || {};
    state.booted = true;
    state.version = b.version || '';
    state.dataDir = b.dataDir || '';
    state.mode = b.mode || '';
    state.settings = Object.assign({}, defaultSettings, b.settings || {});
    state.settings.extPanel = normalizeExtPanelCfg(state.settings.extPanel);
    state.raw = Object.assign({ enabled: false, endpoint: '', token: '', mode: state.settings.aiMode }, b.raw || {});
    root.dataset.theme = state.settings.theme === 'dark' ? 'dark' : 'light';
    renderSettings();
  }
  function showOfflineState(msg) {
    state.sessions = []; state.tunnels = []; state.services = []; state.plugins = []; state.timeline = []; state.rawLog = [];
    state.currentId = null; state.files = []; state.filesLoadedFor = null;
    renderTerm();
    renderFiles();
    renderTargets();
    renderTimeline();
    renderPlugins();
    renderServicesList();
    showActiveService();
    renderTunnels();
    renderHeader();
    updateCounts();
    $('#setVersion').textContent = 'Logos · 后端未连接';
    $('#sbVer').textContent = 'Logos';
    $('#sbConn').textContent = '后端未连接';
    $('#sbDot').className = 'dot err';
    $('#wsOnline').textContent = '未连接';
    $('#wsDot').className = 'dot err';
    $('#sessTree').innerHTML = '<div class="empty err"><b>后端未连接</b>' + esc(msg || '无法调用 RPC') + '</div>';
    $('#setRawEndpoint').textContent = '后端未连接';
  }
  async function init() {
    wireStatic();
    initRuntimeChrome();
    const params = new URLSearchParams(location.search);
    if (params.get('theme') === 'dark') root.dataset.theme = 'dark';
    try {
      const b = await rpc('Bootstrap');
      applyBootstrap(b);
    } catch (e) {
      toast('无法连接后端：' + (e.message || e));
      showOfflineState(e.message || String(e));
      subscribeEvents();
      return;
    }
    await Promise.allSettled([
      loadSessions(),
      loadTunnels(),
      loadServices(),
      loadTimeline(),
      loadPlugins()
    ]);
    loadRawLog();
    subscribeEvents();
    if (params.get('page')) showPage(params.get('page'));
    const wv = params.get('wv') || params.get('view');
    if (wv) showWorkView(wv);
    const ps = params.get('session');
    if (ps && state.sessions.some(s => s.id === ps)) selectSession(ps);
    const th = params.get('theme');
    if (th === 'dark' || th === 'light') setThemeLocal(th, true);
    updateCounts();
  }

  /* ============================================================
   * Shell 扩展面板 / 右键菜单 / Shell 升级 / 命令桥 / 备注
   * ============================================================ */
  let upgCtx = null;
  let stableRunning = false;
  let extRenderedSession = '';
  let ctxHandlers = {};

  function jsRandHex3() {
    const a = '0123456789abcdef';
    let s = '';
    for (let i = 0; i < 6; i++) s += a[(Math.random() * 16) | 0];
    return s;
  }
  function jsRandPwd() {
    const abc = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
    let s = '';
    for (let i = 0; i < 12; i++) s += abc[(Math.random() * abc.length) | 0];
    return s;
  }

  function filesUpsellHtml(s) {
    return '<div class="up-card">'
      + '<div class="up-top"><div class="up-ico">' + EXT_ICON.layers + '</div><div style="min-width:0">'
      + '<div class="up-eyebrow">仅命令执行 · ' + esc(s.payload || 'cmd') + '</div>'
      + '<h2>升级 Shell 后可管理文件</h2>'
      + '<p>支持文件管理与加密通道，原地切换当前会话。</p>'
      + '</div></div>'
      + '<div class="up-actions" style="margin-top:16px">'
      + '<button class="btn primary" type="button" data-xp-act="upgrade">' + EXT_ICON.bolt + ' 升级 Shell</button>'
      + '<button class="btn ghost" type="button" data-xp-act="bridge">启用命令桥（降级）</button>'
      + '</div>'
      + '</div>';
  }
  function sideUpsellHtml(s) {
    return '<div class="side-upsell"><b>仅命令执行</b><span>升级后可管理文件</span>'
      + '<button class="btn primary sm" type="button" data-xp-act="upgrade">升级</button></div>';
  }

  async function patchSessionMeta(id, patch, okMsg) {
    try {
      const saved = await rpc('PatchSession', id, patch);
      const idx = state.sessions.findIndex(s => s.id === id);
      if (saved && idx >= 0) state.sessions[idx] = saved;
      renderTree();
      renderHeader();
      updateCounts();
      if (okMsg) toast(okMsg);
      scheduleTimelineRefresh();
      return saved;
    } catch (e) {
      toast('保存失败：' + (e.message || e));
      return null;
    }
  }

  /* ---------- 扩展弹窗基础 ---------- */
  function openExtModal(innerHtml, cls) {
    const root = $('#extModalRoot');
    root.innerHTML = '<div class="ext-modal" id="extModalBackdrop"><div class="modal-card ' + (cls || 'mid') + '">' + innerHtml + '</div></div>';
    const back = $('#extModalBackdrop');
    back.addEventListener('mousedown', e => { if (e.target === back) closeExtModal(); });
    $$('[data-xm-close]', root).forEach(b => b.addEventListener('click', closeExtModal));
  }
  function closeExtModal() {
    if ((upgCtx && upgCtx.running) || stableRunning) return;
    const root = $('#extModalRoot');
    if (root) root.innerHTML = '';
    upgCtx = null;
  }

  function openNoteModal(s) {
    s = s || currentSession();
    if (!s) { toast('请先选择会话'); return; }
    openExtModal(
      '<div class="mc-head"><span class="mc-title">编辑备注</span><span class="mc-badge">' + esc(s.name || s.id) + '</span><button class="mc-close" type="button" data-xm-close>×</button></div>'
      + '<div class="mc-body"><label class="fld"><textarea id="extNoteInput" placeholder="入口机 · 已拿 www-data · 可写 /uploads">' + esc(s.note || '') + '</textarea></label></div>'
      + '<div class="mc-foot"><span class="hint">最多 2000 字</span><span class="grow"></span>'
      + '<button class="btn ghost sm" type="button" data-xm-close>取消</button>'
      + '<button class="btn primary sm" id="extNoteSave" type="button">保存备注</button></div>',
      'mid noanim'
    );
    const input = $('#extNoteInput');
    setTimeout(() => { if (input) { input.focus(); input.setSelectionRange(input.value.length, input.value.length); } }, 0);
    $('#extNoteSave').addEventListener('click', async () => {
      const val = String($('#extNoteInput').value || '').trim().slice(0, 2000);
      const saved = await patchSessionMeta(s.id, { note: val }, '备注已保存');
      if (saved) {
        renderExtensionPanel();
        closeExtModal();
      }
    });
  }

  async function renameSession(s) {
    const name = await askModal({ title: '重命名会话', label: '名称', value: s.name || '', placeholder: '例如 web-02', okText: '保存' });
    if (name === null || name === undefined) return;
    if (!String(name).trim()) { toast('名称不能为空'); return; }
    await patchSessionMeta(s.id, { name: String(name).trim() }, '已重命名为 ' + String(name).trim());
    renderTerm();
  }
  function existingGroups() {
    const seen = new Set();
    const list = [];
    state.sessions.forEach(x => {
      const g = String(x.group || '').trim();
      if (g && !seen.has(g)) { seen.add(g); list.push(g); }
    });
    return list;
  }
  async function moveSessionGroup(s) {
    const groups = existingGroups().filter(g => g !== String(s.group || '').trim());
    const group = await askModal({
      title: '移动到分组',
      label: '分组名称（留空表示未分组）',
      value: s.group || '',
      placeholder: groups.length ? '选择已有分组或输入新分组' : '例如 攻防演练 · 2026',
      okText: '移动',
      suggestions: groups,
    });
    if (group === null || group === undefined) return;
    const target = String(group).trim();
    if (target === String(s.group || '').trim()) return;
    await patchSessionMeta(s.id, { group: target }, target ? '已移动到「' + target + '」' : '已移出分组');
  }

  /* ---------- 右键菜单 ---------- */
  function hideCtxMenu() {
    const m = $('#ctxMenu');
    if (m) { m.hidden = true; m.innerHTML = ''; }
    ctxHandlers = {};
  }
  function showCtxMenu(x, y, items) {
    const m = $('#ctxMenu');
    if (!m) return;
    let html = '';
    ctxHandlers = {};
    items.forEach(it => {
      if (it.sep) { html += '<div class="ctx-sep"></div>'; return; }
      if (it.head) { html += '<div class="ctx-head">' + esc(it.head) + '</div>'; return; }
      const id = it.id || ('m' + Math.random().toString(36).slice(2));
      if (it.action) ctxHandlers[id] = it.action;
      html += '<button type="button" class="ctx-item' + (it.danger ? ' danger' : '') + '" role="menuitem" data-mi="' + esc(id) + '"' + (it.disabled ? ' disabled' : '') + '>'
        + (it.icon || '') + '<span>' + esc(it.label) + '</span>' + (it.k ? '<span class="k">' + esc(it.k) + '</span>' : '') + '</button>';
    });
    m.innerHTML = html;
    m.hidden = false;
    m.style.left = '0px'; m.style.top = '0px';
    const w = m.offsetWidth, h = m.offsetHeight;
    m.style.left = Math.max(8, Math.min(x, window.innerWidth - w - 8)) + 'px';
    m.style.top = Math.max(8, Math.min(y, window.innerHeight - h - 8)) + 'px';
  }
  function initCtxMenuClicks() {
    const m = $('#ctxMenu');
    if (!m || m.dataset.bound) return;
    m.dataset.bound = '1';
    m.addEventListener('click', e => {
      const btn = e.target.closest('[data-mi]');
      if (!btn || btn.disabled) return;
      const fn = ctxHandlers[btn.dataset.mi];
      hideCtxMenu();
      if (fn) { try { fn(); } catch (err) { toast(String(err.message || err)); } }
    });
  }

  async function renameFileEntry(idx) {
    const s = currentSession();
    const e = state.files[idx];
    if (!s || !e) return;
    const p = entryPath(e, fileCwd(s));
    const name = await askModal({ title: '重命名', label: '新名称（位于 ' + parentPath(p) + '）', value: e.name || '', okText: '重命名' });
    if (name === null || name === undefined) return;
    const nn = String(name).trim();
    if (!nn || /[\\/]/.test(nn) || nn === '.' || nn === '..') { toast('名称无效（不能包含路径分隔符）'); return; }
    try {
      await rpc('RenameFile', s.id, p, joinPath(parentPath(p), nn));
      toast('已重命名为 ' + nn);
      refreshFiles();
    } catch (err) {
      toast('重命名失败：' + (err.message || err));
    }
  }

  function openSessionCtxMenu(x, y, s) {
    selectSession(s.id);
    const canUpgrade = s.payload === 'cmd_get' || s.payload === 'cmd_post';
    const items = [
      { head: (s.name || s.id) + ' · ' + hostOf(s.url) },
      { id: 'select', label: '设为当前会话', icon: EXT_ICON.play, action: () => { selectSession(s.id); showPage('work'); } },
      { id: 'rename', label: '重命名…', icon: EXT_ICON.edit, action: () => renameSession(s) },
      { id: 'note', label: '编辑备注…', icon: EXT_ICON.note, action: () => openNoteModal(s) },
      { id: 'group', label: '移动到分组…', icon: EXT_ICON.folder, action: () => moveSessionGroup(s) },
      { sep: true },
      { id: 'test', label: '测试连接', icon: EXT_ICON.pulse, action: () => testSession(s.id) },
      { id: 'copyurl', label: '复制 URL', icon: EXT_ICON.copy, action: () => copyText(s.url || '', '已复制 URL') },
      { id: 'ext', label: '打开扩展面板', icon: EXT_ICON.layers, action: () => { state.extOpen = true; persistExtOpen(); renderExtensionPanel(); } }
    ];
    if (canUpgrade) items.push({ id: 'upgrade', label: '升级 Shell…', icon: EXT_ICON.bolt, action: () => openUpgradeModal(s) });
    items.push({ sep: true });
    items.push({ id: 'del', label: '删除连接', icon: EXT_ICON.trash, danger: true, action: () => deleteSessionById(s.id) });
    showCtxMenu(x, y, items);
  }
  function openFileCtxMenu(x, y, idx) {
    const s = currentSession();
    const e = state.files[idx];
    if (!s || !e) return;
    const p = entryPath(e, fileCwd(s));
    const isDir = isDirEntry(e);
    const items = [
      { head: e.name || p },
      { id: 'open', label: isDir ? '打开目录' : '编辑文件', icon: EXT_ICON.edit, action: () => openEntry(idx) },
      isDir ? null : { id: 'dl', label: '下载', icon: EXT_ICON.copy, action: () => downloadRemoteFile(e, p) },
      { id: 'copypath', label: '复制路径', icon: EXT_ICON.copy, action: () => copyText(p, '已复制路径') },
      { sep: true },
      { id: 'rename', label: '重命名…', icon: EXT_ICON.edit, action: () => renameFileEntry(idx) },
      { id: 'del', label: '删除', icon: EXT_ICON.trash, danger: true, action: () => deleteRemoteFile(e, p) }
    ].filter(Boolean);
    showCtxMenu(x, y, items);
  }
  function openTunnelCtxMenu(x, y, t) {
    const items = [
      { head: t.name || t.id },
      { id: 'open', label: '打开隧道页签', icon: EXT_ICON.tunnel, action: () => { showPage('work'); showWorkView('tunnels'); } },
      { id: 'copy', label: '复制监听地址', icon: EXT_ICON.copy, action: () => copyText(t.listenAddr || '', '已复制监听地址') }
    ];
    showCtxMenu(x, y, items);
  }
  function openBlockCtxMenu(x, y, blk) {
    const cmdEl = blk.querySelector('.cmd');
    const outEl = blk.querySelector('.out');
    const cmd = cmdEl ? cmdEl.textContent : '';
    const out = outEl ? outEl.textContent : '';
    const items = [
      { head: '命令块' },
      { id: 'copy-cmd', label: '复制命令', icon: EXT_ICON.copy, action: () => copyText(cmd, '已复制命令') },
      { id: 'copy-out', label: '复制输出', icon: EXT_ICON.copy, action: () => copyText(out, '已复制输出') },
      { id: 'copy-both', label: '复制命令 + 输出', icon: EXT_ICON.copy, action: () => copyText(cmd + '\n' + out, '已复制命令与输出') },
      { id: 'rerun', label: '重跑', icon: EXT_ICON.play, action: () => { if (cmd.trim()) runCommand(cmd); } }
    ];
    showCtxMenu(x, y, items);
  }
  function onGlobalContextMenu(e) {
    if (e.target.closest('input,textarea,[contenteditable]')) return;
    const xw = e.target.closest('#xtermWrap');
    if (xw) {
      e.preventDefault();
      const s = currentSession();
      const sel = xterm && xterm.getSelection ? xterm.getSelection() : '';
      showCtxMenu(e.clientX, e.clientY, [
        { head: '终端' + (s ? ' · ' + (s.name || s.id) : '') },
        { id: 'tx-copy', label: '复制选中', icon: EXT_ICON.copy, disabled: !sel, action: () => copyText(sel, '已复制选中内容') },
        { id: 'tx-paste', label: '粘贴', icon: EXT_ICON.edit, action: () => {
          if (!s) return;
          if (!navigator.clipboard || !navigator.clipboard.readText) { toast('剪贴板不可用，请用 Ctrl+V'); return; }
          navigator.clipboard.readText().then(t => { if (t) { stableWrite(s.id, t); if (xterm) xterm.focus(); } }, err => toast('读取剪贴板失败：' + (err.message || err)));
        } },
        { sep: true },
        { id: 'tx-clear', label: '清屏', icon: EXT_ICON.trash, action: () => { if (xterm) xterm.clear(); } }
      ]);
      return;
    }
    const snode = e.target.closest('#sessTree .snode');
    if (snode) {
      e.preventDefault();
      if (snode.dataset.tun) {
        const t = state.tunnels.find(x => x.id === snode.dataset.tun);
        if (t) openTunnelCtxMenu(e.clientX, e.clientY, t);
        return;
      }
      if (snode.dataset.session) {
        const s = state.sessions.find(x => x.id === snode.dataset.session);
        if (s) openSessionCtxMenu(e.clientX, e.clientY, s);
      }
      return;
    }
    const frow = e.target.closest('#fsTree .trow[data-fs-idx], #filesTable .frow[data-fs-idx]');
    if (frow) {
      e.preventDefault();
      openFileCtxMenu(e.clientX, e.clientY, Number(frow.dataset.fsIdx));
      return;
    }
    const blk = e.target.closest('#term .blk');
    if (blk) {
      e.preventDefault();
      openBlockCtxMenu(e.clientX, e.clientY, blk);
      return;
    }
    e.preventDefault();
    hideCtxMenu();
  }

  /* ---------- 扩展面板 ---------- */
  function persistExtOpen() {
    try { localStorage.setItem('logos.extOpen', state.extOpen ? '1' : '0'); } catch (e) {}
  }
  function extPayloadTag(s) {
    const p = s.payload || '';
    const cls = p === 'logos' ? 'violet' : ((p === 'cmd_get' || p === 'cmd_post') ? 'warn' : (isStableShell(s) ? 'violet' : ''));
    return '<span class="tag ' + cls + '" style="height:18px;line-height:16px;font-size:9.5px;padding:0 6px">' + esc(p || (isReverse(s) ? 'reverse' : (isBind(s) ? 'bind' : 'php'))) + '</span>';
  }
  function extCapsRowsHtml(s) {
    const rows = [];
    const isRev = isStableShell(s);
    rows.push('<div class="xp-cap-row"><span class="xp-cap on"><i></i>可用</span><span class="xp-cap-name">执行</span><span class="xp-cap-desc">' + (isRev ? '原生' : '命令') + '</span></div>');
    if (isRev) {
      rows.push('<div class="xp-cap-row"><span class="xp-cap on"><i></i>可用</span><span class="xp-cap-name">交互</span><span class="xp-cap-desc">PTY</span></div>');
      if (!stableFileSupported(s)) {
        rows.push('<div class="xp-cap-row"><span class="xp-cap off"><i></i>不可用</span><span class="xp-cap-name">文件</span><span class="xp-cap-desc">需重新生成稳定 Shell</span></div>');
      } else {
        const fOn = stableFileEnabled(s);
        rows.push('<div class="xp-cap-row"><span class="xp-cap ' + (fOn ? 'on' : 'off') + '"><i></i>' + (fOn ? '可用' : '关闭') + '</span><span class="xp-cap-name">文件</span><span class="xp-cap-desc">' + (fOn ? '按需使用' : '未开启') + '</span>'
          + '<button class="btn sm ghost" style="margin-left:auto;height:20px;padding:0 6px;font-size:9.5px" type="button" data-xp-act="' + (fOn ? 'stable-files-off' : 'stable-files-on') + '">' + (fOn ? '关闭' : '开启') + '</button></div>');
      }
    } else if (sessionHasFile(s)) {
      const bridge = sessionHasBridge(s);
      rows.push('<div class="xp-cap-row"><span class="xp-cap ' + (bridge ? 'deg' : 'on') + '"><i></i>可用</span><span class="xp-cap-name">文件</span><span class="xp-cap-desc">' + (bridge ? '命令桥' : '原生') + '</span></div>');
    } else {
      rows.push('<div class="xp-cap-row"><span class="xp-cap off"><i></i>不可用</span><span class="xp-cap-name">文件</span><span class="xp-cap-desc">需升级</span></div>');
    }
    const fixed = !!(s.extra && s.extra.ttyWrapper === 'script');
    rows.push('<div class="xp-cap-row"><span class="xp-cap ' + (isRev || fixed || (s.extra && s.extra.ttyState === 'fixed') ? 'on' : 'off') + '"><i></i>' + (isRev || fixed || (s.extra && s.extra.ttyState === 'fixed') ? '可用' : '待检测') + '</span><span class="xp-cap-name">TTY</span><span class="xp-cap-desc">' + (isRev ? '原生' : (fixed ? 'script' : '伪终端')) + '</span></div>');
    rows.push('<div class="xp-cap-row"><span class="xp-cap on"><i></i>可用</span><span class="xp-cap-name">隧道</span><span class="xp-cap-desc">' + tunnelsForView().length + ' 条</span></div>');
    return rows.join('');
  }
  function extUpgradeBlockHtml(s) {
    const isRev = isStableShell(s);
    const p = s.payload || '';
    if (p === 'cmd_get' || p === 'cmd_post') {
      if (sessionHasBridge(s)) {
        return '<div class="xp-ok">' + EXT_ICON.check + ' 命令桥 · 降级</div>'
          + '<div style="margin-top:7px;display:flex;gap:6px;flex-wrap:wrap"><button class="btn sm" type="button" data-xp-act="upgrade">' + EXT_ICON.bolt + ' 升级 Shell</button>'
          + '<button class="btn sm ghost" type="button" data-xp-act="bridge-off">退出</button></div>';
      }
      return '<div class="xp-cta"><button class="btn primary" type="button" data-xp-act="upgrade">' + EXT_ICON.bolt + ' 升级 Shell</button></div>';
    }
    if (p === 'logos') return '<div class="xp-ok">' + EXT_ICON.check + ' Logos Shell</div>';
    if (isRev) return '<div class="xp-ok">' + EXT_ICON.check + ' ' + esc(shellTypeInfo(s).label) + '</div>';
    return '<div class="xp-ok">' + EXT_ICON.check + ' ' + esc(p || 'WebShell') + ' · 文件可用</div>';
  }
  function extTtyHtml(s) {
    if (isStableShell(s)) {
      return '<div class="xp-tty-top"><span class="xp-tty-state tty"><span class="dot ok"></span>交互通道</span></div>';
    }
    const fixed = !!(s.extra && s.extra.ttyWrapper === 'script');
    const det = state.extTty.get(s.id);
    if (fixed) {
      return '<div class="xp-tty-top"><span class="xp-tty-state fixed"><span class="dot ok"></span>已固化 TTY</span></div>'
        + '<button class="btn sm" type="button" data-xp-act="tty-detect">重新检测</button>';
    }
    if (det) {
      const stateText = det.state === 'tty' ? '交互 TTY' : (det.state === 'semi' ? '半交互' : '伪终端');
      const stateCls = det.state === 'pseudo' ? 'pseudo' : 'tty';
      let html = '<div class="xp-tty-top"><span class="xp-tty-state ' + stateCls + '"><span class="dot ' + (det.state === 'pseudo' ? 'warn' : 'ok') + '"></span>' + stateText + '</span></div>';
      html += '<div class="xp-tty-lines">'
        + '<div class="dim">' + esc(det.platform || '—') + (det.term ? ' · TERM=' + esc(det.term) : ' · TERM=(empty)') + (det.size ? ' · size=' + esc(det.size) : '') + '</div>'
        + '<div class="ok">工具：' + esc((det.tools || []).join(' · ') || '—') + '</div>'
        + '<div>' + esc(det.message || '') + '</div>'
        + '</div>';
      if (det.canFix) html += '<button class="btn sm primary" type="button" data-xp-act="tty-fix">固化 TTY</button>';
      html += '<button class="btn sm ghost" type="button" data-xp-act="tty-detect">重新检测</button>';
      return html;
    }
    return '<div class="xp-tty-top"><span class="xp-tty-state pseudo"><span class="dot warn"></span>未检测</span></div>'
      + '<button class="btn sm" type="button" data-xp-act="tty-detect">检测 TTY</button>';
  }
  function extSnippetsHtml() {
    const byCat = {};
    state.extSnippets.forEach(x => { (byCat[x.cat] = byCat[x.cat] || []).push(x); });
    const cats = ['全部'].concat(Object.keys(byCat));
    const chips = cats.map((c, i) => '<button type="button" class="xp-snip-cat' + (i === 0 ? ' on' : '') + '" data-xp-act="snip-cat" data-cat="' + esc(c) + '">' + esc(c) + '</button>').join('');
    const groups = Object.keys(byCat).map(cat =>
      '<div class="xp-snip-group" data-cat="' + esc(cat) + '"><div class="xp-snip-cat-label">' + esc(cat) + '</div>'
      + byCat[cat].map(x => '<div class="xp-snip"><code title="' + esc(x.text) + '">' + esc(x.text) + '</code><button type="button" data-xp-act="fill-cmd" data-cmd="' + esc(x.text) + '">填入</button></div>').join('')
      + '</div>'
    ).join('');
    return '<div class="xp-snip-search"><input id="xpSnipSearch" type="text" placeholder="搜索命令 / 标签…" autocomplete="off" spellcheck="false"></div>'
      + '<div class="xp-snip-cats">' + chips + '</div>'
      + '<div class="xp-snip-list" id="xpSnipList">' + groups + '</div>';
  }
  function filterExtSnippets() {
    const input = $('#xpSnipSearch');
    const q = input ? input.value.trim().toLowerCase() : '';
    const chip = $('.xp-snip-cat.on');
    const cat = chip ? chip.dataset.cat : '全部';
    $$('#xpSnipList .xp-snip-group').forEach(g => {
      const groupOk = (cat === '全部' || g.dataset.cat === cat);
      let any = false;
      $$('.xp-snip', g).forEach(row => {
        const code = row.querySelector('code');
        const text = code ? String(code.title || code.textContent || '').toLowerCase() : '';
        const ok = groupOk && (!q || text.indexOf(q) >= 0);
        row.hidden = !ok;
        if (ok) any = true;
      });
      g.hidden = !any;
    });
  }
  function extTunnelsHtml(s) {
    const list = state.tunnels.filter(t => t.sessionId === s.id || (t.kind === 'listen' && !t.sessionId)).slice(0, 5);
    if (!list.length) {
      return '<div class="xp-mini-row"><span class="nm" style="color:var(--faint)">当前会话暂无隧道</span><button class="act" type="button" data-xp-act="tun-new">新建</button></div>';
    }
    return list.map(t => '<div class="xp-mini-row"><span class="dot ' + (t.state === 'running' ? 'ok' : '') + '"></span><span class="nm">' + esc(t.name || t.id) + '</span><span>' + esc(shortAddr(t.listenAddr || '—')) + '</span><button class="act" type="button" data-xp-act="copy-tunnel" data-v="' + esc(t.listenAddr || '') + '">复制</button></div>').join('')
      + '<div style="margin-top:7px"><button class="btn sm" type="button" data-xp-act="tun-new">' + EXT_ICON.tunnel + ' 新建隧道</button></div>';
  }
  function extActivityHtml(s) {
    const rows = (state.timeline || []).filter(ev => {
      const sid = ev.session || '';
      return sid === s.id || sid === (s.name || '') || (ev.summary && String(ev.summary).indexOf(s.name || s.id) >= 0);
    }).slice(0, 3);
    if (!rows.length) return '<div class="xp-mini-row"><span class="nm" style="color:var(--faint)">暂无活动</span></div>';
    return rows.map(ev => '<div class="xp-mini-row"><span class="time">' + esc(fmtClock(ev.ts)) + '</span><span class="nm" style="color:var(--muted)">' + esc(ev.summary || ev.action || '') + '</span></div>').join('');
  }

  function renderExtensionPanel() {
    const panel = $('#extPanel');
    const body = $('#extBody');
    if (!panel || !body) return;
    panel.classList.toggle('collapsed', !state.extOpen);
    const s = currentSession();
    const badge = $('#extBadge');
    if (badge) badge.textContent = s ? (s.name || s.id) : '—';
    if (!s) {
      body.innerHTML = '<div class="xp-empty"><b>未选择会话</b></div>';
      return;
    }
    const cfg = normalizeExtPanelCfg(state.settings.extPanel);
    state.settings.extPanel = cfg;
    const sections = {
      overview: () => '<div class="xp-card"><div class="xp-card-head"><b>会话概况</b><span class="right">' + esc(s.group || '') + '</span></div><div class="xp-card-body">'
        + '<div class="xp-id"><span class="dot ' + stateInfo(s).dot + '"></span><span class="nm">' + esc(s.name || s.id) + '</span>' + shellTypeTagHtml(s) + extPayloadTag(s) + '</div>'
        + '<div class="xp-url">' + esc(urlDisplay(s)) + '</div>'
        + '<div class="xp-note">' + EXT_ICON.note + '<span class="txt">' + esc(s.note || '暂无备注') + '</span><button type="button" data-xp-act="note">编辑</button></div>'
        + '<div class="xp-meta"><div class="xp-kv"><span>状态</span><b>' + esc(stateInfo(s).text) + '</b></div>'
        + '<div class="xp-kv"><span>延迟</span><b>' + esc((state.latency.has(s.id) ? state.latency.get(s.id) : '—') + (state.latency.has(s.id) ? ' ms' : '')) + '</b></div>'
        + '<div class="xp-kv"><span>参数</span><b>' + esc(s.param || '—') + '</b></div>'
        + '<div class="xp-kv"><span>传输通道</span><b>' + (s.payload === 'logos' ? 'Logos 加密' : (sessionHasBridge(s) ? '命令桥' : (isStableShell(s) ? (isHTTPChannel(s) ? 'HTTP 通道' : '稳定流') : (String(s.payload || '').indexOf('mini_') === 0 ? 'mini' : '明文')))) + '</b></div></div>'
        + '<div class="xp-actions">'
        + '<button class="btn" type="button" data-xp-act="test">' + EXT_ICON.pulse + ' 测试连接</button>'
        + '<button class="btn" type="button" data-xp-act="rev">' + EXT_ICON.rev + ' 反向 Shell</button>'
        + '<button class="btn" type="button" data-xp-act="tun-new">' + EXT_ICON.tunnel + ' 新建隧道</button>'
        + '<button class="btn" type="button" data-xp-act="gen">' + EXT_ICON.bolt + ' 生成 WebShell</button>'
        + '</div></div></div>',
      stable: () => {
        const ti = shellTypeInfo(s);
        if (isStableShell(s)) {
          const addr = (s.extra && s.extra.remote) || s.url || '—';
          return '<div class="xp-card"><div class="xp-card-head"><b>稳定 Shell</b><span class="right">' + esc(ti.label) + '</span></div><div class="xp-card-body">'
            + '<div class="xp-tty-lines"><div class="ok">' + esc(addr) + '</div></div>'
            + '<div class="xp-actions" style="grid-template-columns:1fr"><button class="btn" type="button" data-xp-act="stable-goto">' + EXT_ICON.play + ' 在终端使用</button></div>'
            + '</div></div>';
        }
        if (!isWebshell(s)) return '';
        return '<div class="xp-card"><div class="xp-card-head"><b>稳定 Shell</b><span class="right">当前 · ' + esc(ti.label) + '</span></div><div class="xp-card-body">'
          + '<div class="xp-stb-desc">写入 PHP 代理并后台启动，生成独立稳定会话；原 WebShell 保留。</div>'
          + '<div class="xp-stb-modes">'
          + '<div class="xp-stb-mode"><b>反向 Shell</b><span>目标回连本机</span><button class="btn sm primary" type="button" data-xp-act="stable" data-mode="reverse">反向回连</button></div>'
          + '<div class="xp-stb-mode"><b>正向 Shell</b><span>本机连接目标</span><button class="btn sm" type="button" data-xp-act="stable" data-mode="bind">正向监听</button></div>'
          + '<div class="xp-stb-mode"><b>正向 · 复用 Web 端口</b><span></span><button class="btn sm" type="button" data-xp-act="stable" data-mode="http">HTTP 通道</button></div>'
          + '</div>'
          + '</div></div>';
      },
      caps: () => '<div class="xp-card"><div class="xp-card-head"><b>能力与升级</b><span class="right">' + (sessionHasFile(s) ? (isStableShell(s) ? 'exec · pty · file' : (sessionHasBridge(s) ? 'exec · file:cmd' : 'exec · file')) : (isStableShell(s) ? 'exec · pty' : 'exec')) + '</span></div><div class="xp-card-body">'
        + '<div class="xp-caps">' + extCapsRowsHtml(s) + '</div>' + extUpgradeBlockHtml(s)
        + '</div></div>',
      tty: () => '<div class="xp-card"><div class="xp-card-head"><b>终端固化</b></div><div class="xp-card-body xp-tty">'
        + extTtyHtml(s) + '</div></div>',
      snippets: () => '<div class="xp-card"><div class="xp-card-head"><b>快捷命令</b><span class="right">' + state.extSnippets.length + ' 条</span></div><div class="xp-card-body">'
        + extSnippetsHtml() + '</div></div>',
      tunnels: () => '<div class="xp-card"><div class="xp-card-head"><b>隧道与回连</b><span class="right">' + tunnelsForView().length + ' 条</span></div><div class="xp-card-body">'
        + extTunnelsHtml(s) + '</div></div>',
      activity: () => '<div class="xp-card"><div class="xp-card-head"><b>最近活动</b><span class="right">审计</span></div><div class="xp-card-body">'
        + extActivityHtml(s) + '</div></div>'
    };
    const html = cfg.order
      .filter(id => cfg.enabled[id] && typeof sections[id] === 'function')
      .map(id => sections[id]())
      .filter(Boolean)
      .join('');
    const prevTop = extRenderedSession === s.id ? body.scrollTop : 0;
    body.innerHTML = (html || '<div class="xp-empty"><b>暂无组件</b><br><button class="btn sm" type="button" data-xp-act="customize" style="margin-top:9px">组件管理</button></div>')
      + '<div class="xp-last"><button type="button" data-xp-act="customize">自定义组件</button></div>';
    extRenderedSession = s.id;
    body.scrollTop = prevTop;
  }

  /* ---------- 组件自定义 ---------- */
  function saveExtPanelCfg(cfg) {
    state.settings.extPanel = normalizeExtPanelCfg(cfg);
    renderExtensionPanel();
    saveSettings({ extPanel: state.settings.extPanel }, { silent: true });
  }
  function openExtCustomizer() {
    let first = true;
    const renderCfg = () => {
      const cfg = normalizeExtPanelCfg(state.settings.extPanel);
      const order = cfg.order;
      const rows = order.map((id, idx) => {
        const m = EXT_MODULES.find(x => x.id === id);
        if (!m) return '';
        const on = !!cfg.enabled[id];
        const isFirst = idx === 0, isLast = idx === order.length - 1;
        return '<div class="xp-cfg-row' + (on ? '' : ' off') + '">'
          + '<span class="xp-cfg-idx">' + (idx + 1) + '</span>'
          + '<div class="xp-cfg-main"><div class="xp-cfg-name">' + esc(m.name) + (m.tag ? '<span class="xp-cfg-tag">' + esc(m.tag) + '</span>' : '') + '</div><div class="xp-cfg-desc">' + esc(m.desc) + '</div></div>'
          + '<div class="xp-cfg-order">'
          + '<button class="xp-ord" type="button" data-xp-move="up" data-id="' + id + '"' + (isFirst ? ' disabled' : '') + ' title="上移" aria-label="上移">↑</button>'
          + '<button class="xp-ord" type="button" data-xp-move="down" data-id="' + id + '"' + (isLast ? ' disabled' : '') + ' title="下移" aria-label="下移">↓</button>'
          + '</div>'
          + '<label class="xp-sw" title="' + (on ? '关闭组件' : '显示组件') + '"><input type="checkbox" data-xp-toggle="' + id + '"' + (on ? ' checked' : '') + '><span class="track"></span></label>'
          + '</div>';
      }).join('');
      openExtModal(
        '<div class="mc-head"><span class="mc-title">自定义扩展面板</span><button class="mc-close" type="button" data-xm-close>×</button></div>'
        + '<div class="mc-body"><div class="mc-sub">勾选显示，<b>↑ ↓</b> 排序，自动保存。</div>'
        + '<div class="xp-cfg-list" id="xpCfgList">' + rows + '</div></div>'
        + '<div class="mc-foot"><button class="btn ghost sm" id="xpCfgReset" type="button">恢复默认</button><span class="grow"></span>'
        + '<button class="btn primary sm" id="xpCfgDone" type="button">完成</button></div>',
        first ? 'mid' : 'mid noanim'
      );
      first = false;
      const list = $('#xpCfgList');
      if (!list) return;
      list.addEventListener('change', e => {
        const cb = e.target.closest('[data-xp-toggle]');
        if (!cb) return;
        const id = cb.dataset.xpToggle;
        const next = normalizeExtPanelCfg(state.settings.extPanel);
        next.enabled[id] = cb.checked;
        saveExtPanelCfg(next);
        renderCfg();
        const m = EXT_MODULES.find(x => x.id === id);
        toast((cb.checked ? '已显示组件：' : '已关闭组件：') + (m ? m.name : id));
      });
      list.addEventListener('click', e => {
        const btn = e.target.closest('[data-xp-move]');
        if (!btn || btn.disabled) return;
        const next = normalizeExtPanelCfg(state.settings.extPanel);
        const i = next.order.indexOf(btn.dataset.id);
        const j = btn.dataset.xpMove === 'up' ? i - 1 : i + 1;
        if (i < 0 || j < 0 || j >= next.order.length) return;
        const tmp = next.order[i]; next.order[i] = next.order[j]; next.order[j] = tmp;
        saveExtPanelCfg(next);
        renderCfg();
      });
      $('#xpCfgReset').addEventListener('click', () => {
        saveExtPanelCfg(extDefaultPanelConfig());
        renderCfg();
        toast('已恢复默认组件配置');
      });
      $('#xpCfgDone').addEventListener('click', () => { closeExtModal(); toast('组件配置已保存'); });
    };
    renderCfg();
  }

  /* ---------- 命令桥 ---------- */
  function openBridgeModal() {
    const s = currentSession();
    if (!s) return;
    openExtModal(
      '<div class="mc-head"><span class="mc-title">启用命令桥</span><span class="mc-badge">降级 · ' + esc(s.name || s.id) + '</span><button class="mc-close" type="button" data-xm-close>×</button></div>'
      + '<div class="mc-body"><div class="mc-sub">通过命令通道执行文件操作，速度低于原生协议。</div></div>'
      + '<div class="mc-foot"><span class="grow"></span>'
      + '<button class="btn ghost sm" type="button" data-xm-close>取消</button>'
      + '<button class="btn primary sm" id="xpBridgeOk" type="button">启用</button></div>',
      'mid noanim'
    );
    const btn = $('#xpBridgeOk');
    btn.addEventListener('click', async () => {
      btn.disabled = true;
      btn.textContent = '启用中…';
      try {
        const saved = await rpc('SetCmdBridge', s.id, true);
        const idx = state.sessions.findIndex(x => x.id === s.id);
        if (saved && idx >= 0) state.sessions[idx] = saved;
        closeExtModal();
        state.filesLoadedFor = null;
        await loadSessions({ silent: true });
        showPage('work');
        showWorkView('files');
        if (state.currentId === s.id) loadFilesForCurrent(true, { fallbackDot: true });
        renderExtensionPanel();
        toast('已启用命令桥');
      } catch (e) {
        btn.disabled = false;
        btn.textContent = '启用';
        toast('启用失败：' + (e.message || e));
      }
    });
  }
  async function disableCmdBridge(s) {
    try {
      const saved = await rpc('SetCmdBridge', s.id, false);
      const idx = state.sessions.findIndex(x => x.id === s.id);
      if (saved && idx >= 0) state.sessions[idx] = saved;
      state.filesLoadedFor = null;
      await loadSessions({ silent: true });
      renderFiles();
      renderExtensionPanel();
      toast('已退出命令桥');
    } catch (e) {
      toast('操作失败：' + (e.message || e));
    }
  }

  /* ---------- 稳定 Shell 文件管理开关 ---------- */
  async function setStableFiles(s, enabled, opts) {
    if (!s) return;
    try {
      const saved = await rpc('SetStableFiles', s.id, !!enabled);
      const idx = state.sessions.findIndex(x => x.id === s.id);
      if (saved && idx >= 0) state.sessions[idx] = saved;
      state.filesLoadedFor = null;
      state.files = [];
      state.filesErr = '';
      state.selFile = null;
      await loadSessions({ silent: true });
      renderHeader();
      updateCounts();
      renderExtensionPanel();
      if (enabled && opts && opts.openFiles) { showPage('work'); showWorkView('files'); }
      toast(enabled ? '已开启文件管理' : '已关闭文件管理');
    } catch (e) {
      toast((enabled ? '开启' : '关闭') + '失败：' + (e.message || e));
    }
  }

  /* ---------- TTY 检测 / 固化 ---------- */
  async function detectTTY(s) {
    if (!s) return;
    try {
      const res = await rpc('DetectTTY', s.id);
      if (res) state.extTty.set(s.id, res);
      renderExtensionPanel();
      toast(res && res.message ? res.message : '检测完成');
    } catch (e) {
      toast('检测失败：' + (e.message || e));
    }
  }
  async function applyTTYFix(s) {
    if (!s) return;
    try {
      const res = await rpc('ApplyTTYFix', s.id, 'script');
      if (res && res.ok) {
        await loadSessions({ silent: true });
        renderExtensionPanel();
        toast(res.detail || res.message || 'TTY 已固化');
        scheduleTimelineRefresh();
      } else {
        toast('固化失败：' + ((res && res.message) || '未知错误'));
      }
    } catch (e) {
      toast('固化失败：' + (e.message || e));
    }
  }

  /* ---------- Shell 升级 ---------- */
  const UPGRADE_STEP_PLACEHOLDERS = ['探测命令通道', '探测目标环境', '生成 WebShell', '分块写入目标', '回读校验', 'HTTP 握手验证', '切换会话协议'];
  const UPGRADE_TARGETS = [
    { id: 'logos', name: 'Logos Shell', desc: 'AES-256-GCM · 完整文件能力', rec: true },
    { id: 'mini_raw', name: 'mini_raw', desc: '一句话原始 · 无密码', rec: false },
    { id: 'mini_base64', name: 'mini_base64', desc: '一句话 Base64 · 无密码', rec: false }
  ];

  function openUpgradeModal(sIn) {
    const s = sIn || currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (s.payload !== 'cmd_get' && s.payload !== 'cmd_post') {
      toast('仅命令壳支持升级');
      return;
    }
    const st = { target: 'logos', running: false, liveCount: 0, session: s };
    upgCtx = st;
    const defaultFile = () => st.target === 'logos' ? ('logos_' + jsRandHex3() + '.php') : ('sh_' + jsRandHex3() + '.php');
    const defaultPwd = jsRandPwd();
    const targetCards = () => UPGRADE_TARGETS.map(t =>
      '<label class="xp-target' + (t.id === st.target ? ' on' : '') + '" data-upg-target="' + t.id + '">'
      + '<span class="tn">' + esc(t.name) + (t.rec ? '<span class="rec">推荐</span>' : '') + '</span>'
      + '<span class="td">' + esc(t.desc) + '</span></label>'
    ).join('');
    const placeholders = UPGRADE_STEP_PLACEHOLDERS.map((t, i) =>
      '<div class="upg-step" data-placeholder="' + i + '" data-state="wait"><span class="upg-step-ico"></span><div class="upg-step-main"><div class="upg-step-title">' + esc(t) + '</div><div class="upg-step-detail"></div></div></div>'
    ).join('');
    openExtModal(
      '<div class="mc-head"><span class="mc-title">升级 Shell</span><span class="mc-badge" id="upgBadge">' + esc(s.name || s.id) + '</span><button class="mc-close" type="button" data-xm-close>×</button></div>'
      + '<div class="mc-body">'
      + '<div class="mc-sub">写入新的 Shell 文件并原地切换协议，失败不影响当前会话。</div>'
      + '<div class="xp-targets" id="upgTargets">' + targetCards() + '</div>'
      + '<div class="upg-row">'
      + '<label class="fld"><span>写入文件名</span><input id="upgFile" type="text" value="' + esc(defaultFile()) + '" autocomplete="off" spellcheck="false"></label>'
      + '<label class="fld" id="upgPwdWrap"><span>新 Shell 密码</span><input id="upgPwd" type="text" value="' + esc(defaultPwd) + '" autocomplete="off" spellcheck="false"></label>'
      + '</div>'
      + '<details class="upg-sub"><summary>高级选项 · 目录与 URL<span style="margin-left:auto;color:var(--faint)">⌄</span></summary>'
      + '<div style="padding:0 11px 11px"><div class="upg-row" style="margin-top:2px">'
      + '<label class="fld"><span>目标目录（可选）</span><input id="upgDir" type="text" placeholder="自动探测（pwd / cd 当前目录）" autocomplete="off" spellcheck="false"></label>'
      + '<label class="fld"><span>新 Shell 访问 URL（可选）</span><input id="upgUrl" type="text" placeholder="自动推断：原 URL 同目录 + 文件名" autocomplete="off" spellcheck="false"></label>'
      + '</div></div></details>'
      + '<div class="upg-trace"><div class="upg-trace-head"><b>升级进度</b><span class="upg-trace-state" id="upgTraceState">准备中…</span></div><div class="upg-trace-list" id="upgStepList">' + placeholders + '</div><div id="upgResultBox"></div></div>'
      + '</div>'
      + '<div class="mc-foot"><span class="hint" id="upgHint"></span><span class="grow"></span>'
      + '<button class="btn ghost sm" type="button" data-xm-close id="upgCancel" style="margin-right:6px">取消</button>'
      + '<button class="btn primary sm" id="upgStart" type="button">' + EXT_ICON.bolt + ' 开始升级</button></div>',
      'wide'
    );
    $$('#upgTargets .xp-target').forEach(card => {
      card.addEventListener('click', () => {
        if (st.running) return;
        st.target = card.dataset.upgTarget;
        $$('#upgTargets .xp-target').forEach(c => c.classList.toggle('on', c === card));
        const fileEl = $('#upgFile'); if (fileEl) fileEl.value = defaultFile();
        const pwdWrap = $('#upgPwdWrap'); if (pwdWrap) pwdWrap.hidden = st.target !== 'logos';
        const badge = $('#upgBadge'); if (badge) badge.textContent = s.name || s.id;
      });
    });
    const startBtn = $('#upgStart');
    startBtn.addEventListener('click', () => startUpgrade(st));
  }

  function upgradeStepsHtml(steps) {
    return (steps || []).map(step => {
      const ok = step.ok !== false;
      return '<div class="upg-step" data-state="' + (ok ? 'ok' : 'fail') + '">'
        + '<span class="upg-step-ico">' + (ok ? '✓' : '×') + '</span>'
        + '<div class="upg-step-main"><div class="upg-step-title">' + esc(step.title || step.stage || '') + '</div>'
        + '<div class="upg-step-detail">' + esc(step.detail || '') + (step.latencyMs ? ' · ' + step.latencyMs + ' ms' : '') + '</div></div></div>';
    }).join('');
  }
  function handleUpgradeStepEvent(evt) {
    if (!upgCtx || !upgCtx.running) return;
    const d = evt.data || {};
    if (d.sessionId && upgCtx.session && d.sessionId !== upgCtx.session.id) return;
    const step = d.step || {};
    const list = $('#upgStepList');
    if (!list) return;
    const row = document.createElement('div');
    row.className = 'upg-step';
    row.dataset.state = step.ok ? 'ok' : 'fail';
    row.innerHTML = '<span class="upg-step-ico">' + (step.ok ? '✓' : '×') + '</span>'
      + '<div class="upg-step-main"><div class="upg-step-title">' + esc(step.title || evt.text || '') + '</div>'
      + '<div class="upg-step-detail">' + esc(step.detail || '') + (step.latencyMs ? ' · ' + step.latencyMs + ' ms' : '') + '</div></div>';
    const ph = list.querySelector('.upg-step[data-placeholder="' + upgCtx.liveCount + '"]');
    if (ph) ph.replaceWith(row); else list.appendChild(row);
    upgCtx.liveCount++;
    const next = list.querySelector('.upg-step[data-placeholder="' + upgCtx.liveCount + '"]');
    if (next) next.dataset.state = 'run';
    list.scrollTop = list.scrollHeight;
    const hint = $('#upgHint');
    if (hint) hint.textContent = step.ok ? '' : ('失败：' + (step.title || ''));
  }

  async function startUpgrade(st) {
    if (st.running) return;
    st.running = true;
    st.liveCount = 0;
    const startBtn = $('#upgStart');
    const cancelBtn = $('#upgCancel');
    if (startBtn) { startBtn.disabled = true; startBtn.innerHTML = '<span class="mini-spin" style="display:inline-block;width:10px;height:10px;border:1.5px solid rgba(255,255,255,.35);border-top-color:currentColor;border-radius:50%;animation:xpspin .75s linear infinite"></span> 升级中…'; }
    if (cancelBtn) cancelBtn.disabled = true;
    $$('#upgTargets .xp-target').forEach(c => c.style.pointerEvents = 'none');
    const hint = $('#upgHint');
    if (hint) { hint.className = 'hint'; hint.textContent = ''; }
    const stateEl = $('#upgTraceState');
    if (stateEl) { stateEl.className = 'upg-trace-state'; stateEl.textContent = '执行中…'; }
    const list = $('#upgStepList');
    if (list) {
      list.innerHTML = UPGRADE_STEP_PLACEHOLDERS.map((t, i) =>
        '<div class="upg-step" data-placeholder="' + i + '" data-state="' + (i === 0 ? 'run' : 'wait') + '"><span class="upg-step-ico"></span><div class="upg-step-main"><div class="upg-step-title">' + esc(t) + '</div><div class="upg-step-detail"></div></div></div>'
      ).join('');
    }
    const resBox = $('#upgResultBox');
    if (resBox) resBox.innerHTML = '';
    const req = {
      sessionId: st.session.id,
      target: st.target,
      filename: ($('#upgFile') ? $('#upgFile').value.trim() : ''),
      password: st.target === 'logos' && $('#upgPwd') ? $('#upgPwd').value.trim() : '',
      targetDir: $('#upgDir') ? $('#upgDir').value.trim() : '',
      targetUrl: $('#upgUrl') ? $('#upgUrl').value.trim() : ''
    };
    try {
      const res = await rpc('UpgradeSession', req);
      st.running = false;
      if (startBtn) { startBtn.disabled = false; startBtn.innerHTML = EXT_ICON.bolt + ' 重新升级'; }
      if (cancelBtn) cancelBtn.disabled = false;
      $$('#upgTargets .xp-target').forEach(c => c.style.pointerEvents = '');
      if (!res) throw new Error('升级返回为空');
      renderUpgradeFinal(res, st);
    } catch (e) {
      st.running = false;
      if (startBtn) { startBtn.disabled = false; startBtn.innerHTML = EXT_ICON.bolt + ' 重试升级'; }
      if (cancelBtn) cancelBtn.disabled = false;
      $$('#upgTargets .xp-target').forEach(c => c.style.pointerEvents = '');
      const h = $('#upgHint');
      if (h) { h.className = 'hint err'; h.textContent = '升级请求失败：' + (e.message || e); }
      const sEl = $('#upgTraceState');
      if (sEl) { sEl.className = 'upg-trace-state err'; sEl.textContent = '失败'; }
      if (resBox) {
        resBox.insertAdjacentHTML('beforeend',
          '<div class="upg-result bad"><div class="upg-res-head"><span class="upg-res-tag">升级失败</span><span class="upg-res-title">请求未完成，原会话保持不变</span><span class="upg-res-proto">' + esc(st.session.payload) + ' 未变</span></div>'
          + '<div class="upg-res-msg">' + esc(e.message || String(e)) + '</div></div>'
        );
      }
    }
  }

  function renderUpgradeFinal(res, st) {
    const list = $('#upgStepList');
    if (list) list.innerHTML = upgradeStepsHtml(res.steps || []);
    const stateEl = $('#upgTraceState');
    const hint = $('#upgHint');
    const resBox = $('#upgResultBox');
    const s = st.session;
    if (res.ok) {
      const updated = res.session || s;
      const idx = state.sessions.findIndex(x => x.id === updated.id);
      if (idx >= 0) state.sessions[idx] = updated; else state.sessions.push(updated);
      state.filesLoadedFor = null;
      state.files = [];
      state.selFile = null;
      state.cwdBySession.set(updated.id, '.');
      state.extTty.delete(updated.id);
      if (state.currentId === updated.id) {
        try { state.latency.set(updated.id, state.latency.get(updated.id) || 0); } catch (e) {}
      }
      renderTree();
      renderHeader();
      updateCounts();
      renderFiles();
      renderExtensionPanel();
      loadSessions({ silent: true }).then(() => {
        if (state.currentId === updated.id) loadFilesForCurrent(true, { fallbackDot: true });
      }).catch(() => {});
      scheduleTimelineRefresh();
      if (stateEl) { stateEl.className = 'upg-trace-state ok'; stateEl.textContent = '完成'; }
      if (hint) { hint.className = 'hint ok'; hint.textContent = ''; }
      if (resBox) {
        resBox.insertAdjacentHTML('beforeend',
          '<div class="upg-result"><div class="upg-res-head"><span class="upg-res-tag">升级成功</span><span class="upg-res-title">已切换为 ' + esc(updated.payload) + '</span></div>'
          + '<div class="upg-res-grid"><div class="upg-kv"><span>新 URL</span><b>' + esc(res.url || updated.url || '') + '</b></div>'
          + '<div class="upg-kv"><span>参数</span><b>' + esc(updated.param || 'lgs') + '</b></div>'
          + '<div class="upg-kv"><span>能力</span><b>' + esc((updated.capabilities || []).join(' · ') || 'exec · file') + '</b></div>'
          + '<div class="upg-kv"><span>文件名</span><b>' + esc(res.fileName || '—') + '</b></div></div>'
          + '<div class="upg-res-actions"><button class="btn primary sm" id="upgGoFiles" type="button">进入文件页签</button><button class="btn ghost sm" type="button" id="upgCloseDone">关闭</button></div></div>'
        );
        const go = $('#upgGoFiles');
        if (go) go.addEventListener('click', () => {
          if (upgCtx) upgCtx.running = false;
          closeExtModal();
          showWorkView('files');
          refreshFiles();
        });
        const cl = $('#upgCloseDone');
        if (cl) cl.addEventListener('click', () => { if (upgCtx) upgCtx.running = false; closeExtModal(); });
      }
      return;
    }
    if (stateEl) { stateEl.className = 'upg-trace-state err'; stateEl.textContent = '已回滚'; }
    if (hint) { hint.className = 'hint err'; hint.textContent = ''; }
    if (resBox) {
      resBox.insertAdjacentHTML('beforeend',
        '<div class="upg-result bad"><div class="upg-res-head"><span class="upg-res-tag">升级失败</span><span class="upg-res-title">当前会话未修改</span></div>'
        + '<div class="upg-res-msg">' + esc(res.message || '升级未完成') + '</div>'
        + '<div class="upg-res-actions"><button class="btn sm primary" type="button" id="upgFailClose">关闭</button></div></div>'
      );
      const b = $('#upgFailClose');
      if (b) b.addEventListener('click', () => { if (upgCtx) upgCtx.running = false; closeExtModal(); });
    }
  }

  /* ---------- 稳定 Shell：WebShell → 反向 / 正向 Shell ---------- */
  function openStableModal(s, mode) {
    s = s || currentSession();
    if (!s) { toast('请先选择会话'); return; }
    if (!isWebshell(s)) { toast('仅 WebShell 会话支持转为稳定 Shell'); return; }
    mode = mode === 'bind' ? 'bind' : (mode === 'http' ? 'http' : 'reverse');
    stableRunning = false;
    const urlHost = hostOf(s.url) !== '—' ? hostOf(s.url) : '127.0.0.1';
    const defHost = (m) => m === 'bind' ? '127.0.0.1' : '';
    const head = '<div class="mc-head"><span class="mc-title">转为稳定 Shell</span><span class="mc-badge">' + esc(s.name || s.id) + '</span><button class="mc-close" type="button" data-xm-close>×</button></div>';
    const body = '<div class="mc-body">'
      + '<div class="mc-sub">写入 PHP 代理并后台启动，生成独立稳定 Shell 会话；原 WebShell 保留。</div>'
      + '<div class="xp-targets" id="stbModes" style="grid-template-columns:1fr 1fr;margin-top:10px">'
      + '<button type="button" class="xp-target' + (mode === 'reverse' ? ' on' : '') + '" data-stb-mode="reverse" title="目标主动回连本机监听端口"><span class="tn">反向 Shell</span></button>'
      + '<button type="button" class="xp-target' + (mode === 'bind' ? ' on' : '') + '" data-stb-mode="bind" title="目标监听端口，由本机主动连接"><span class="tn">正向 Shell</span></button>'
      + '<button type="button" class="xp-target' + (mode === 'http' ? ' on' : '') + '" data-stb-mode="http" style="grid-column:1/-1" title="不开放新端口，经现有 Web 端口承载 PTY"><span class="tn">正向 Shell · 复用 Web 端口</span></button>'
      + '</div>'
      + '<div class="upg-row" id="stbNetRow" style="margin-top:11px">'
      + '<label class="fld"><span id="stbHostLabel">回连地址（目标可访问的本机 IP）</span><input id="stbHost" type="text" placeholder="例如 10.10.20.1" autocomplete="off" spellcheck="false"></label>'
      + '<label class="fld"><span>端口</span><input id="stbPort" type="text" value="4444" autocomplete="off" spellcheck="false"><span class="hint" id="stbPortHint">本机监听端口</span></label>'
      + '</div>'
      + '<div class="upg-row" id="stbConnectWrap" hidden>'
      + '<label class="fld"><span>本机连接地址（只填主机 / 可达地址）</span><input id="stbConnect" type="text" value="' + esc(urlHost) + '" autocomplete="off" spellcheck="false"><span class="hint">端口取上方监听端口</span></label>'
      + '</div>'
      + '<details class="upg-sub"><summary>高级选项 · 代理文件名与目录（通常留空）<span style="margin-left:auto;color:var(--faint)">⌄</span></summary>'
      + '<div style="padding:0 11px 11px"><div class="upg-row" style="margin-top:2px">'
      + '<label class="fld"><span>代理文件名（可选）</span><input id="stbFile" type="text" placeholder="自动生成 tunnel_xxxx.php" autocomplete="off" spellcheck="false"></label>'
      + '<label class="fld"><span>目标目录（可选）</span><input id="stbDir" type="text" placeholder="默认当前工作目录" autocomplete="off" spellcheck="false"></label>'
      + '</div>'
      + '<div class="upg-row" id="stbPublicUrlRow" hidden><label class="fld" style="grid-column:1/-1"><span>Web 访问地址（可选，仅 HTTP 模式）</span><input id="stbPublicUrl" type="text" placeholder="默认按 WebShell URL 同目录推导" autocomplete="off" spellcheck="false"><span class="hint">脚本改写为其他 Web 根目录映射时填写完整 URL</span></label></div>'
      + '</div></details>'
      + '<div class="upg-trace"><div class="upg-trace-head"><b>转换进度</b><span class="upg-trace-state" id="stbTraceState">准备中…</span></div><div class="upg-trace-list" id="stbStepList"></div><div id="stbResultBox"></div></div>'
      + '</div>'
      + '<div class="mc-foot"><span class="hint" id="stbFootHint"></span><span class="grow"></span>'
      + '<button class="btn ghost sm" type="button" data-xm-close id="stbCancel">取消</button>'
      + '<button class="btn primary sm" id="stbStart" type="button">' + EXT_ICON.bolt + ' 开始转换</button></div>';
    openExtModal(head + body, 'wide');
    const hostEl = $('#stbHost');
    const connectWrap = $('#stbConnectWrap');
    const portHint = $('#stbPortHint');
    const applyMode = (m) => {
      mode = m === 'bind' ? 'bind' : (m === 'http' ? 'http' : 'reverse');
      $$('#stbModes .xp-target').forEach(c => c.classList.toggle('on', c.dataset.stbMode === mode));
      const netRow = $('#stbNetRow');
      if (netRow) netRow.hidden = mode === 'http';
      const pubRow = $('#stbPublicUrlRow');
      if (pubRow) pubRow.hidden = mode !== 'http';
      if (mode !== 'http') {
        $('#stbHostLabel').textContent = mode === 'bind' ? '目标监听地址' : '回连地址';
        hostEl.placeholder = mode === 'bind' ? '127.0.0.1（或 0.0.0.0）' : '例如 10.10.20.1';
        hostEl.value = defHost(mode);
        portHint.textContent = mode === 'bind' ? '目标端口' : '监听端口';
      } else {
        hostEl.value = '';
        portHint.textContent = '无需端口';
      }
      connectWrap.hidden = mode !== 'bind';
    };
    applyMode(mode);
    $$('#stbModes .xp-target').forEach(c => c.addEventListener('click', () => {
      if (stableRunning) return;
      applyMode(c.dataset.stbMode);
    }));
    $('#stbStart').addEventListener('click', () => startStabilize(s, mode));
  }

  function handleStableStepEvent(evt) {
    const d = evt.data || {};
    const step = d.step || {};
    const list = $('#stbStepList');
    if (!list) return;
    const row = document.createElement('div');
    row.className = 'upg-step';
    row.dataset.state = step.ok === false ? 'fail' : 'ok';
    row.innerHTML = '<span class="upg-step-ico">' + (step.ok === false ? '×' : '✓') + '</span>'
      + '<div class="upg-step-main"><div class="upg-step-title">' + esc(step.title || evt.text || '') + '</div>'
      + '<div class="upg-step-detail">' + esc(step.detail || '') + (step.latencyMs ? ' · ' + step.latencyMs + ' ms' : '') + '</div></div>';
    list.appendChild(row);
    list.scrollTop = list.scrollHeight;
    const hint = $('#stbFootHint');
    if (hint && step.ok === false) { hint.className = 'hint err'; hint.textContent = '失败：' + (step.title || ''); }
  }

  async function startStabilize(s, mode) {
    if (stableRunning) return;
    const isHttpMode = mode === 'http';
    const host = String(($('#stbHost') && $('#stbHost').value) || '').trim();
    const port = parseInt(String(($('#stbPort') && $('#stbPort').value) || '0').trim(), 10) || 0;
    const connectHost = mode === 'bind' && $('#stbConnect') ? String($('#stbConnect').value || '').trim() : '';
    const publicUrl = isHttpMode && $('#stbPublicUrl') ? String($('#stbPublicUrl').value || '').trim() : '';
    if (!isHttpMode) {
      if (!host) { toast(mode === 'bind' ? '请填写目标监听地址' : '请填写回连地址'); if ($('#stbHost')) $('#stbHost').focus(); return; }
      if (port < 1 || port > 65535) { toast('端口需在 1-65535 之间'); if ($('#stbPort')) $('#stbPort').focus(); return; }
    }
    stableRunning = true;
    const startBtn = $('#stbStart');
    const cancelBtn = $('#stbCancel');
    if (startBtn) { startBtn.disabled = true; startBtn.innerHTML = '<span class="mini-spin" style="display:inline-block;width:10px;height:10px;border:1.5px solid rgba(255,255,255,.35);border-top-color:currentColor;border-radius:50%;animation:xpspin .75s linear infinite"></span> 转换中…'; }
    if (cancelBtn) cancelBtn.disabled = true;
    $$('#stbModes .xp-target').forEach(c => c.style.pointerEvents = 'none');
    $$('.ext-modal input').forEach(i => { i.disabled = true; });
    const list = $('#stbStepList');
    if (list) list.innerHTML = '<div class="upg-step" data-state="run"><span class="upg-step-ico"><span class="mini-spin"></span></span><div class="upg-step-main"><div class="upg-step-title">' + (isHttpMode ? '写入 HTTP 通道代理…' : '写入 tunnel.php 代理…') + '</div><div class="upg-step-detail"></div></div></div>';
    const stateEl = $('#stbTraceState');
    if (stateEl) { stateEl.className = 'upg-trace-state'; stateEl.textContent = '执行中…'; }
    const resBox = $('#stbResultBox');
    if (resBox) resBox.innerHTML = '';
    const req = {
      sessionId: s.id, mode,
      host: isHttpMode ? '' : host,
      port: isHttpMode ? 0 : port,
      connectHost: mode === 'bind' ? connectHost : '',
      publicUrl: publicUrl,
      filename: $('#stbFile') ? $('#stbFile').value.trim() : '',
      targetDir: $('#stbDir') ? $('#stbDir').value.trim() : ''
    };
    try {
      const res = await rpc('StabilizeSession', req);
      stableRunning = false;
      if (startBtn) { startBtn.disabled = false; startBtn.innerHTML = EXT_ICON.bolt + ' 重新转换'; }
      if (cancelBtn) cancelBtn.disabled = false;
      $$('#stbModes .xp-target').forEach(c => c.style.pointerEvents = '');
      $$('.ext-modal input').forEach(i => { i.disabled = false; });
      if (!res) throw new Error('转换返回为空');
      if (list) list.innerHTML = upgradeStepsHtml(res.steps || []);
      if (res.ok) {
        if (stateEl) { stateEl.className = 'upg-trace-state ok'; stateEl.textContent = '完成'; }
        const foot = $('#stbFootHint'); if (foot) { foot.className = 'hint'; foot.textContent = ''; }
        await loadSessions({ silent: true });
        await loadTunnels({ silent: true });
        if (res.session && res.session.id) selectSession(res.session.id);
        showPage('work'); showWorkView('term');
        const stable = res.session || {};
        const ti = shellTypeInfo(stable);
        if (resBox) {
          resBox.insertAdjacentHTML('beforeend',
            '<div class="upg-result"><div class="upg-res-head"><span class="upg-res-tag">转换成功</span><span class="upg-res-title">已创建 ' + esc(ti.label) + ' 会话</span><span class="upg-res-proto">' + esc(stable.name || stable.id || '') + '</span></div>'
            + '<div class="upg-res-grid"><div class="upg-kv"><span>会话类型</span><b>' + esc(ti.label) + '</b></div>'
            + '<div class="upg-kv"><span>连接地址</span><b>' + esc((stable.extra && stable.extra.remote) || stable.url || '—') + '</b></div>'
            + '<div class="upg-kv"><span>代理脚本</span><b>' + esc(res.scriptPath || (stable.extra && stable.extra.scriptPath) || '—') + '</b></div>'
            + '<div class="upg-kv"><span>来源</span><b>' + esc(s.name || s.id) + '</b></div></div>'
            + '<div class="upg-res-actions"><button class="btn primary sm" id="stbGoTerm" type="button">在终端使用</button><button class="btn ghost sm" type="button" id="stbDoneClose">关闭</button></div></div>'
          );
          const go = $('#stbGoTerm');
          if (go) go.addEventListener('click', () => { stableRunning = false; closeExtModal(); showPage('work'); showWorkView('term'); });
          const cl = $('#stbDoneClose');
          if (cl) cl.addEventListener('click', () => { stableRunning = false; closeExtModal(); });
        }
      } else {
        if (stateEl) { stateEl.className = 'upg-trace-state err'; stateEl.textContent = '失败'; }
        const foot = $('#stbFootHint'); if (foot) { foot.className = 'hint err'; foot.textContent = ''; }
        if (resBox) {
          const switchHttp = mode === 'bind'
            ? '<button class="btn sm" type="button" id="stbSwitchHttp">改用「复用 Web 端口」</button>'
            : '';
          resBox.insertAdjacentHTML('beforeend',
            '<div class="upg-result bad"><div class="upg-res-head"><span class="upg-res-tag">转换失败</span><span class="upg-res-title">' + esc(res.message || '未能建立稳定连接') + '</span><span class="upg-res-proto">WebShell 未修改</span></div>'
            + '<div class="upg-res-actions"><button class="btn sm primary" type="button" id="stbRetryClose">调整参数</button>' + switchHttp + '</div></div>'
          );
          const b = $('#stbRetryClose');
          if (b) b.addEventListener('click', () => { const rb = $('#stbResultBox'); if (rb) rb.innerHTML = ''; });
          const sw = $('#stbSwitchHttp');
          if (sw) sw.addEventListener('click', () => { stableRunning = false; openStableModal(s, 'http'); });
        }
      }
    } catch (e) {
      stableRunning = false;
      if (startBtn) { startBtn.disabled = false; startBtn.innerHTML = EXT_ICON.bolt + ' 重试转换'; }
      if (cancelBtn) cancelBtn.disabled = false;
      $$('#stbModes .xp-target').forEach(c => c.style.pointerEvents = '');
      $$('.ext-modal input').forEach(i => { i.disabled = false; });
      const foot = $('#stbFootHint');
      if (foot) { foot.className = 'hint err'; foot.textContent = '请求失败：' + (e.message || e); }
      const stateEl2 = $('#stbTraceState');
      if (stateEl2) { stateEl2.className = 'upg-trace-state err'; stateEl2.textContent = '失败'; }
    }
  }

  /* ---------- 扩展动作分发 ---------- */
  function onGlobalExtClick(e) {
    const actEl = e.target.closest('[data-xp-act]');
    if (!actEl) return;
    const act = actEl.dataset.xpAct;
    const s = currentSession();
    if (act === 'upgrade') { if (s) openUpgradeModal(s); else toast('请先选择会话'); return; }
    if (act === 'bridge') { if (s) openBridgeModal(); return; }
    if (act === 'bridge-off') { if (s) disableCmdBridge(s); return; }
    if (act === 'stable-files-on') { if (s) setStableFiles(s, true, { openFiles: true }); return; }
    if (act === 'stable-files-off') { if (s) setStableFiles(s, false); return; }
    if (act === 'note') { if (s) openNoteModal(s); return; }
    if (act === 'test') { if (s) testSession(s.id); return; }
    if (act === 'files') { showPage('work'); showWorkView('files'); return; }
    if (act === 'tun-new') { openTunModal(); return; }
    if (act === 'rev') { openTunModal('listen'); return; }
    if (act === 'stable') { if (s) openStableModal(s, actEl.dataset.mode || 'reverse'); else toast('请先选择会话'); return; }
    if (act === 'stable-goto') { closeExtModal(); showPage('work'); showWorkView('term'); return; }
    if (act === 'tun-tab') { showPage('work'); showWorkView('tunnels'); return; }
    if (act === 'gen') { openGenModal(); return; }
    if (act === 'customize') { openExtCustomizer(); return; }
    if (act === 'copy-tunnel') { copyText(actEl.dataset.v || '', '已复制监听地址'); return; }
    if (act === 'tty-detect') { if (s) detectTTY(s); return; }
    if (act === 'tty-fix') { if (s) applyTTYFix(s); return; }
    if (act === 'snip-cat') {
      $$('.xp-snip-cat').forEach(b => b.classList.toggle('on', b === actEl));
      filterExtSnippets();
      return;
    }
    if (act === 'fill-cmd') {
      showPage('work');
      showWorkView('term');
      setInputValue(actEl.dataset.cmd || '');
      toast('已填入预输入，可编辑后 Enter 推送');
      return;
    }
  }

  function initExtensionFeatures() {
    initCtxMenuClicks();
    try {
      const saved = localStorage.getItem('logos.extOpen');
      if (saved === '0' || saved === '1') state.extOpen = saved === '1';
    } catch (e) {}
    const toggleExt = () => { state.extOpen = !state.extOpen; persistExtOpen(); renderExtensionPanel(); };
    const toggle = $('#extToggleBtn'); if (toggle) toggle.addEventListener('click', toggleExt);
    const close = $('#extCloseBtn'); if (close) close.addEventListener('click', () => { state.extOpen = false; persistExtOpen(); renderExtensionPanel(); });
    const cust = $('#extCustomizeBtn'); if (cust) cust.addEventListener('click', openExtCustomizer);
    const noteEdit = $('#hNoteEdit'); if (noteEdit) noteEdit.addEventListener('click', () => { const s = currentSession(); if (s) openNoteModal(s); else toast('请先选择会话'); });
    document.addEventListener('click', onGlobalExtClick);
    document.addEventListener('input', e => { if (e.target && e.target.id === 'xpSnipSearch') filterExtSnippets(); });
    document.addEventListener('contextmenu', onGlobalContextMenu);
    document.addEventListener('mousedown', e => { if (!e.target.closest('#ctxMenu')) hideCtxMenu(); });
    window.addEventListener('blur', hideCtxMenu);
    window.addEventListener('resize', hideCtxMenu);
    document.addEventListener('scroll', hideCtxMenu, true);
    document.addEventListener('keydown', e => {
      if (e.key !== 'Escape') return;
      hideCtxMenu();
      if ($('#askModal').hidden && $('#extModalRoot') && $('#extModalRoot').innerHTML) closeExtModal();
    });
  }

  /* ============================================================
   * 静态事件绑定
   * ============================================================ */
  function wireStatic() {
    initExtensionFeatures();
    /* 顶栏 */
    $('#themeBtn').addEventListener('click', () => changeTheme(root.dataset.theme === 'light' ? 'dark' : 'light'));
    $$('[data-set-theme]').forEach(b => b.addEventListener('click', () => changeTheme(b.dataset.setTheme)));
    $('#rawBtn').addEventListener('click', toggleRaw);
    $('#rawFeedClose').addEventListener('click', () => $('#rawFeed').classList.remove('on'));

    /* 左轨导航 */
    $$('.rail-btn[data-nav]').forEach(b => b.addEventListener('click', () => showPage(b.dataset.nav)));
    $('#aboutBtn').addEventListener('click', () => {
      toast('Logos ' + (state.version || '') + ' · made with ♥ by 探姬_Official');
    });

    /* 设置页 */
    $('#aiMode').addEventListener('change', async () => {
      const v = $('#aiMode').value === 'silent' ? 'silent' : 'visible';
      const ok = await saveSettings({ aiMode: v }, { toast: v === 'visible' ? '接管模式：界面可见（命令路由到终端）' : '接管模式：静默执行（仅写日志与审计）' });
      if (ok) await refreshRawInfo();
    });
    $('#copyPrompt').addEventListener('click', () => {
      if (!state.raw.enabled || !state.raw.token) { toast('请先开启 AI 接管以获取端点与 token'); return; }
      copyText(buildPrompt(), '已复制 AI 接管提示词');
    });
    $('#offlineSw').addEventListener('click', () => {
      const next = !state.settings.offline;
      saveSettings({ offline: next }, { toast: next ? '离线模式已开启' : '离线模式已关闭' });
    });
    $('#updateCheck').addEventListener('click', checkUpdate);
    $('#updateApply').addEventListener('click', applyUpdate);

    /* 工作区页签 */
    $$('.wvtab').forEach(t => t.addEventListener('click', () => showWorkView(t.dataset.wvTab)));
    $$('[data-workview]').forEach(b => b.addEventListener('click', () => {
      showPage('work');
      showWorkView(b.dataset.workview);
    }));

    /* 会话 */
    $('#newSessBtn').addEventListener('click', () => openConnModal(null));
    $('#tgtNewBtn').addEventListener('click', () => openConnModal(null));
    $('#editSessBtn').addEventListener('click', onEditSession);
    $('#sessTree').addEventListener('click', onTreeClick);
    $$('[data-conn-close]').forEach(b => b.addEventListener('click', closeConnModal));
    connModal.addEventListener('mousedown', e => { if (e.target === connModal) closeConnModal(); });
    $('#connSave').addEventListener('click', saveConn);
    $('#connDetect').addEventListener('click', detectConn);
    $('#connPayload').addEventListener('change', () => {
      connSyncBadge();
      connResetFeedback(!!connModal.dataset.editId);
    });
    ['connUrl', 'connParam', 'connPassword', 'connMethod', 'connEncode', 'connProxy'].forEach(id => {
      $('#' + id).addEventListener('input', () => { if (!connBusy) connResetFeedback(!!connModal.dataset.editId); });
    });
    $('#connDelete').addEventListener('click', () => {
      const id = connModal.dataset.editId;
      if (id) deleteSessionById(id);
    });

    /* 终端：稳定 Shell 由 xterm.js 直接承接按键，WebShell 走内联命令提示符；预输入面板单独承接编辑后推送 */
    document.addEventListener('keydown', e => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;
      const t = e.target;
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) return;
      const cur = currentSession();
      if (state.page !== 'work' || state.workView !== 'term' || !cur) return;
      const modalRoot = $('#extModalRoot');
      if (modalRoot && modalRoot.innerHTML) return;
      if (preInputOpen()) return;
      if (isStableShell(cur)) { sendStableKey(e, cur); return; }
      onTermKey(e);
    });
    document.addEventListener('paste', e => {
      const t = e.target;
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) return;
      const cur = currentSession();
      if (state.page !== 'work' || state.workView !== 'term' || !cur) return;
      const modalRoot = $('#extModalRoot');
      if (modalRoot && modalRoot.innerHTML) return;
      if (preInputOpen()) return;
      const text = (e.clipboardData && e.clipboardData.getData('text/plain')) || '';
      if (!text) return;
      e.preventDefault();
      if (isStableShell(cur)) {
        stableWrite(cur.id, text);
        if (xterm) { try { xterm.focus(); } catch (err) { /* ignore */ } }
        return;
      }
      if (text.indexOf('\n') >= 0) openPreInput(text.replace(/\r\n?/g, '\n'));
      else setTermLine((state.termLine || '') + text);
    });
    if (window.ResizeObserver) {
      const xw = $('#xtermWrap');
      if (xw) new ResizeObserver(() => {
        const cur = currentSession();
        if (cur && isStableShell(cur) && state.page === 'work' && state.workView === 'term') fitXterm();
      }).observe(xw);
    }
    window.addEventListener('resize', () => {
      const cur = currentSession();
      if (cur && isStableShell(cur) && state.page === 'work' && state.workView === 'term') fitXterm();
    });

    /* 预输入面板 */
    const preBtn = $('#preInputBtn');
    if (preBtn) preBtn.addEventListener('click', () => { if (preInputOpen()) closePreInput(); else openPreInput(); });
    const preClose = $('#preInputClose');
    if (preClose) preClose.addEventListener('click', closePreInput);
    inputEl.addEventListener('input', autoGrow);
    let imeComposing = false;
    inputEl.addEventListener('compositionstart', () => { imeComposing = true; });
    inputEl.addEventListener('compositionend', () => { imeComposing = false; });
    inputEl.addEventListener('keydown', e => {
      if (e.key === 'Escape') { e.preventDefault(); closePreInput(); return; }
      if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && !imeComposing && e.keyCode !== 229) {
        e.preventDefault();
        submitInput();
      }
    });
    $('#sendBtn').addEventListener('click', submitInput);
    $('#term').addEventListener('click', onTermClick);

    /* 粘贴 */
    $('#pasteBtn').addEventListener('click', openPasteModal);
    $$('[data-paste-close]').forEach(b => b.addEventListener('click', closePasteModal));
    pasteModal.addEventListener('mousedown', e => { if (e.target === pasteModal) closePasteModal(); });
    $('#pasteInput').addEventListener('input', updatePasteMeta);
    $('#pasteOnly').addEventListener('click', () => {
      const text = pasteRaw;
      closePasteModal();
      if (!text.trim()) { toast('没有可粘贴的内容'); return; }
      setInputValue(text);
      toast('已填入预输入（未执行）');
    });
    $('#pasteRun').addEventListener('click', async () => {
      const lines = pasteRaw.split('\n').map(l => l.trim()).filter(Boolean);
      closePasteModal();
      if (!lines.length) { toast('没有可执行的命令'); return; }
      if (!currentSession()) { toast('请先选择会话'); return; }
      const run = lines.slice(0, 50);
      toast('开始逐行执行 ' + run.length + ' 条命令…');
      for (const line of run) {
        await runCommand(line);
      }
      if (lines.length > run.length) toast('仅执行前 ' + run.length + ' 条（其余 ' + (lines.length - run.length) + ' 条已忽略）');
    });

    /* 文件 */
    const fileInput = $('#fsFileInput');
    [['fsUploadBtn', null], ['fsUploadBtn2', null], ['filesUploadBtn', null]].forEach(pair => {
      const b = $('#' + pair[0]);
      if (b) b.addEventListener('click', () => {
        const s = currentSession();
        if (!s) { toast('请先选择会话'); return; }
        if (!sessionHasFile(s)) { toast('当前会话未开启文件管理'); return; }
        fileInput.click();
      });
    });
    fileInput.addEventListener('change', () => {
      const files = Array.from(fileInput.files || []);
      fileInput.value = '';
      uploadFiles(files);
    });
    $('#fsMkdirBtn').addEventListener('click', mkdirRemote);
    $('#filesMkdirBtn').addEventListener('click', mkdirRemote);
    $('#fsRefreshBtn').addEventListener('click', refreshFiles);
    $('#filesRefreshBtn').addEventListener('click', refreshFiles);
    $('#fsOpenTabBtn').addEventListener('click', () => { showWorkView('files'); refreshFiles(); });
    $('#filesDownloadSel').addEventListener('click', () => {
      const s = currentSession();
      if (!s || !sessionHasFile(s) || !state.selFile || !state.selFile.entry) { toast('请先选择一个文件'); return; }
      if (isDirEntry(state.selFile.entry)) { toast('目录不支持直接下载'); return; }
      downloadRemoteFile(state.selFile.entry, entryPath(state.selFile.entry, fileCwd(s)));
    });
    $('#fsTree').addEventListener('click', onFsTreeClick);
    $('#fsTree').addEventListener('dblclick', onFsTreeDbl);
    $('#filesTable').addEventListener('click', onFilesTableClick);
    $('#filesTable').addEventListener('dblclick', onFilesTableDbl);
    $('#fsPath').addEventListener('click', onCrumbClick);
    $('#filesCrumbs').addEventListener('click', onCrumbClick);
    const drop = $('#localDrop');
    drop.addEventListener('click', () => $('#fsFileInput').click());
    ['dragenter', 'dragover'].forEach(ev => drop.addEventListener(ev, e => { e.preventDefault(); drop.classList.add('over'); }));
    ['dragleave', 'dragend'].forEach(ev => drop.addEventListener(ev, () => drop.classList.remove('over')));
    drop.addEventListener('drop', e => {
      e.preventDefault();
      drop.classList.remove('over');
      const files = e.dataTransfer ? Array.from(e.dataTransfer.files || []) : [];
      if (files.length) uploadFiles(files);
    });

    /* 隧道 */
    $('#tunNewBtn').addEventListener('click', () => openTunModal());
    $('#tunnelGrid').addEventListener('click', onTunnelGridClick);
    $$('[data-tun-close]').forEach(b => b.addEventListener('click', closeTunModal));
    tunModal.addEventListener('mousedown', e => { if (e.target === tunModal) closeTunModal(); });
    $('#tunKind').addEventListener('change', () => { $('#tunTestHint').textContent = ''; syncTunKind(true); });
    $('#tunPreflightBtn').addEventListener('click', onTunPreflight);
    $('#tunCreate').addEventListener('click', onTunCreate);

    /* 服务 */
    $('#newSvcBtn').addEventListener('click', openSvcModal);
    $$('[data-svc-close]').forEach(b => b.addEventListener('click', closeSvcModal));
    svcModal.addEventListener('mousedown', e => { if (e.target === svcModal) closeSvcModal(); });
    $('#svcType').addEventListener('change', () => {
      const p = defaultPortOf($('#svcType').value);
      if (p) $('#svcPort').value = String(p);
    });
    $('#svcAuth').addEventListener('change', syncSvcAuth);
    $('#svcConnect').addEventListener('click', () => saveService(false));
    $('#svcTest').addEventListener('click', () => saveService(true));
    $('#svcList').addEventListener('click', e => {
      const item = e.target.closest('.svc-item[data-svc-id]');
      if (!item) return;
      state.activeSvcId = item.dataset.svcId;
      renderServicesList();
      showActiveService();
    });
    $('#svcPane').addEventListener('click', onSvcPaneClick);
    $('#redisCmd').addEventListener('keydown', e => {
      if (e.key === 'Enter' && !e.isComposing && e.keyCode !== 229) {
        e.preventDefault();
        const sv = activeService();
        if (sv && sv.type === 'redis') runRedisCmd(sv);
      }
    });
    $('#mysqlSql').addEventListener('input', () => {
      const sv = activeService();
      if (sv) svcSt(sv).mysqlSql = $('#mysqlSql').value;
    });
    $('#mysqlSql').addEventListener('keydown', e => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing) {
        e.preventDefault();
        runMysql(activeService());
      }
    });
    $('#mysqlRun').addEventListener('click', () => runMysql(activeService()));
    $('#sshCmd').addEventListener('keydown', e => {
      if (e.key === 'Enter' && !e.isComposing && e.keyCode !== 229) {
        e.preventDefault();
        runSsh(activeService());
      }
    });
    $('#sshRun').addEventListener('click', () => runSsh(activeService()));
    $('#ftpFileInput').addEventListener('change', () => {
      const f = $('#ftpFileInput').files[0];
      $('#ftpFileInput').value = '';
      const sv = state.services.find(s => s.id === ftpUploadTarget) || activeService();
      if (sv && f) ftpUpload(sv, f);
    });

    /* 生成器 */
    $$('[data-gen-close]').forEach(b => b.addEventListener('click', closeGenModal));
    genModal.addEventListener('mousedown', e => { if (e.target === genModal) closeGenModal(); });
    $$('[data-gen-type]').forEach(b => b.addEventListener('click', () => {
      state.gen.kind = b.dataset.genType;
      $$('[data-gen-type]').forEach(x => x.classList.toggle('active', x === b));
      const mini = state.gen.kind === 'mini';
      $$('.gen-mini-only').forEach(x => { x.hidden = !mini; });
      renderGen();
      scheduleGen();
    }));
    $$('[data-gen-lang]').forEach(b => b.addEventListener('click', () => {
      if (b.disabled) return;
      state.gen.lang = b.dataset.genLang;
      $$('[data-gen-lang]').forEach(x => x.classList.toggle('active', x === b));
      scheduleGen();
    }));
    $('#genParam').addEventListener('input', () => { renderGen(); scheduleGen(); });
    $('#genKey').addEventListener('input', () => scheduleGen());
    $('#genEnc').addEventListener('change', () => { renderGen(); scheduleGen(); });
    $('#genComment').addEventListener('change', scheduleGen);
    $('#genShort').addEventListener('change', scheduleGen);
    $('#genKeyBtn').addEventListener('click', genKeyRandom);
    $('#genCopy').addEventListener('click', () => {
      if (!state.gen.code) { toast('暂无代码可复制'); return; }
      copyText(state.gen.code, '已复制 WebShell 代码');
    });
    $('#genDownload').addEventListener('click', () => {
      if (!state.gen.code) { toast('暂无代码可下载'); return; }
      const name = state.gen.filename || 'shell.php';
      downloadBlob(name, new Blob([state.gen.code], { type: 'text/plain;charset=utf-8' }));
      toast('已下载 ' + name);
    });
    $('#genDeploy').addEventListener('click', genDeploy);

    /* 文件编辑弹窗 */
    $$('[data-editor-close]').forEach(b => b.addEventListener('click', closeEditorModal));
    editorModal.addEventListener('mousedown', e => { if (e.target === editorModal) closeEditorModal(); });
    $('#editorSave').addEventListener('click', async () => {
      if (!editorCtx || typeof editorCtx.onSave !== 'function') { closeEditorModal(); return; }
      const btn = $('#editorSave');
      const hint = $('#editorHint');
      btn.disabled = true;
      hint.className = 'hint';
      hint.textContent = '保存中…';
      try {
        await editorCtx.onSave($('#editorText').value);
        btn.disabled = false;
        closeEditorModal();
      } catch (e) {
        btn.disabled = false;
        hint.textContent = '保存失败：' + (e.message || e);
        hint.className = 'hint err';
        toast('保存失败：' + (e.message || e));
      }
    });

    /* 时间线 */
    $('#tlChips').addEventListener('click', e => {
      const chip = e.target.closest('.tchip');
      if (!chip) return;
      state.tlFilter = chip.dataset.filter || '';
      $$('#tlChips .tchip').forEach(c => c.classList.toggle('active', c === chip));
      loadTimeline();
    });
    $('#tlExport').addEventListener('click', exportTimelineMd);
    $('#tlAudit').addEventListener('click', () => {
      const p = (state.dataDir || 'data').replace(/\\/g, '/').replace(/\/+$/, '') + '/run/audit.jsonl';
      copyText(p, '已复制审计文件路径：' + p);
    });

    /* 插件 */
    $('#plugGrid').addEventListener('click', onPlugGridClick);
    $('#plugRefreshBtn').addEventListener('click', () => loadPlugins());
    $('#plugNewBtn').addEventListener('click', () => {
      const dir = (state.dataDir || 'data').replace(/\\/g, '/').replace(/\/+$/, '') + '/plugins/<id>/plugin.json';
      toast('新建插件：将插件目录放到 ' + dir + '（含 command / actions）即可被发现');
    });

    /* 目标页 */
    $('#tgtRefresh').addEventListener('click', () => {
      loadSessions({ silent: false });
      loadTunnels({ silent: true });
      loadServices({ silent: true });
      toast('已刷新目标数据');
    });
    $('#tgtRows').addEventListener('click', e => {
      const b = e.target.closest('[data-open-session]');
      if (!b) return;
      selectSession(b.dataset.openSession);
      showPage('work');
      showWorkView('term');
    });

    /* 全局 Esc 关闭弹窗（askModal 自行处理） */
    document.addEventListener('keydown', e => {
      if (e.key !== 'Escape') return;
      if (!$('#askModal').hidden) return;
      if (!connModal.hidden) closeConnModal();
      if (!tunModal.hidden) closeTunModal();
      if (!svcModal.hidden) closeSvcModal();
      if (!pasteModal.hidden) closePasteModal();
      if (!genModal.hidden) closeGenModal();
      if (!editorModal.hidden) closeEditorModal();
    });
  }

  /* 启动 */
  init();
})();
