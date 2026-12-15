/* ==========================================================================
   Website Monitor · 公共脚本
   Utils：Ajax 与提示
   UI：主题、抽屉、确认框、徽标
   SiteDetail / AlertDetail：站点与报警详情抽屉状态
   AddWebSite：创建监测表单
   ========================================================================== */

class Utils {
    AjaxGet(url, func, errFunc) {
        $.ajax({
            type: "get", url: url, data: "", dataType: 'json', async: true,
            timeout: 40000,
            success: function (data) { func(data); },
            error: function (xhr, textStatus) {
                console.log(xhr, textStatus);
                if (errFunc) errFunc(xhr, textStatus);
            }
        });
    }

    AjaxPost(url, param, func, errFunc) {
        $.ajax({
            type: "post", url: url,
            data: param === "" ? "" : JSON.stringify(param),
            dataType: 'json', async: true,
            timeout: 40000,
            success: function (data) { func(data); },
            error: function (xhr, textStatus) {
                console.log(xhr, textStatus);
                if (errFunc) errFunc(xhr, textStatus);
            }
        });
    }

    ToastShow(msg) {
        UI.toast(msg);
    }
}

/* -------------------------------------------------------------------------- */

const UI = {
    toastTimer: null,
    lastFocus: null,
    confirmLastFocus: null,

    toast(msg) {
        const t = document.getElementById('liveToast');
        if (!t) return;
        const m = document.getElementById('liveToastMsg');
        if (m) m.textContent = msg == null ? '' : String(msg);
        t.classList.add('show');
        clearTimeout(this.toastTimer);
        this.toastTimer = setTimeout(function () { t.classList.remove('show'); }, 2400);
    },

    copy(text) {
        const s = text == null ? '' : String(text);
        if (!s) { this.toast('没有可复制的内容'); return; }

        const done = function () {
            UI.toast(s.length > 60 ? '已复制' : '已复制 ' + s);
        };

        if (window.isSecureContext && navigator.clipboard) {
            navigator.clipboard.writeText(s).then(done).catch(function () {
                UI.copyFallback(s, done);
            });
            return;
        }
        this.copyFallback(s, done);
    },

    // HTTP 内网地址没有 navigator.clipboard，退回到 textarea + execCommand
    copyFallback(text, done) {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.setAttribute('readonly', '');
        ta.style.position = 'fixed';
        ta.style.top = '-1000px';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        ta.setSelectionRange(0, text.length);

        let ok = false;
        try { ok = document.execCommand('copy'); } catch (e) { }
        document.body.removeChild(ta);

        if (ok) done();
        else this.toast('复制失败，请手动选择文本');
    },

    setAccent(name) {
        document.documentElement.setAttribute('data-accent', name);
        try { localStorage.setItem('wm.accent', name); } catch (e) { }
        document.querySelectorAll('.accent-switch button').forEach(function (b) {
            b.classList.toggle('on', b.getAttribute('data-accent') === name);
        });
    },

    toggleDensity() {
        const root = document.documentElement;
        const next = root.getAttribute('data-density') === 'compact' ? 'cozy' : 'compact';
        this.setDensity(next);
        this.toast(next === 'compact' ? '已切换为紧凑模式' : '已切换为舒适模式');
    },

    setDensity(mode) {
        const m = mode === 'compact' ? 'compact' : 'cozy';
        document.documentElement.setAttribute('data-density', m);
        try { localStorage.setItem('wm.density', m); } catch (e) { }
        const btn = document.getElementById('densityBtn');
        if (!btn) return;
        const compact = m === 'compact';
        btn.title = compact ? '当前：紧凑 · 点击切换为舒适' : '当前：舒适 · 点击切换为紧凑';
        btn.setAttribute('aria-pressed', compact ? 'true' : 'false');
        btn.classList.toggle('on', compact);
    },

    setAlertBadge(n) {
        const dot = document.getElementById('topAlertDot');
        const nav = document.getElementById('navAlertCount');
        if (dot) dot.style.display = n > 0 ? '' : 'none';
        if (nav) {
            nav.textContent = n > 99 ? '99+' : String(n);
            nav.style.display = n > 0 ? '' : 'none';
        }
    },

    setSiteCount(n) {
        const el = document.getElementById('navSiteCount');
        if (!el) return;
        el.textContent = String(n);
        el.style.display = n > 0 ? '' : 'none';
    },

    setProbeStatus(online, total) {
        const el = document.getElementById('topProbeText');
        if (!el) return;
        el.textContent = total > 0 ? ('探针 ' + online + '/' + total + ' 在线') : '探针管理';
    },

    openDrawer(id) {
        const trigger = document.activeElement;
        this.closeDrawers();

        const el = document.getElementById(id);
        if (!el) return;

        el.classList.add('open');
        if (!el.hasAttribute('tabindex')) el.setAttribute('tabindex', '-1');

        const mask = document.getElementById('uiMask');
        if (mask) mask.classList.add('open');
        document.body.style.overflow = 'hidden';

        this.lastFocus = trigger;
        try { el.focus({ preventScroll: true }); } catch (e) { el.focus(); }
    },

    // 侧边栏「IP 属地配置」：当前页有设置弹窗就直接打开，否则回退到 href（跳转工具页并自动打开）
    openIPLocSettings() {
        const el = document.getElementById('ipLocModal');
        if (!el || typeof bootstrap === 'undefined' || !bootstrap.Modal) return true;
        bootstrap.Modal.getOrCreateInstance(el).show();
        return false;
    },
    closeDrawers() {
        const back = this.lastFocus;
        this.lastFocus = null;

        document.querySelectorAll('.drawer').forEach(function (d) { d.classList.remove('open'); });
        const mask = document.getElementById('uiMask');
        if (mask) mask.classList.remove('open');
        document.body.style.overflow = '';

        // 关闭抽屉时一并隐藏图表悬浮框/十字线
        ['siteChartHover', 'siteChartCrossV', 'siteChartCrossH'].forEach(function (id) {
            const el = document.getElementById(id);
            if (el) el.style.display = 'none';
        });

        if (back && typeof back.focus === 'function' && document.body.contains(back)) {
            try { back.focus({ preventScroll: true }); } catch (e) { back.focus(); }
        }
    },

    confirm(title, desc, onOk, danger) {
        const mask = document.getElementById('uiConfirmMask');
        if (!mask) { if (window.confirm(title + '\n' + desc)) onOk(); return; }
        document.getElementById('uiConfirmTitle').textContent = title;
        document.getElementById('uiConfirmDesc').textContent = desc;
        const ok = document.getElementById('uiConfirmOk');
        ok.className = 'btn primary';
        ok.style.background = danger ? 'var(--danger)' : '';
        if (danger) {
            // 按操作类型给出更准确的确认文案：清空/删除/其它危险操作
            if (String(title).indexOf('清空') !== -1) ok.textContent = '确认清空';
            else if (String(title).indexOf('删除') !== -1) ok.textContent = '确认删除';
            else ok.textContent = '确认继续';
        } else {
            ok.textContent = '确认';
        }
        this.confirmLastFocus = document.activeElement;
        ok.onclick = function () {
            UI.closeConfirm();
            onOk();
        };
        mask.classList.add('open');
        setTimeout(function () { ok.focus(); }, 0);
    },

    closeConfirm() {
        const back = this.confirmLastFocus;
        this.confirmLastFocus = null;

        const mask = document.getElementById('uiConfirmMask');
        if (mask) mask.classList.remove('open');

        if (back && typeof back.focus === 'function' && document.body.contains(back)) {
            try { back.focus({ preventScroll: true }); } catch (e) { back.focus(); }
        }
    },

    fmtTime(ts) {
        if (!ts) return '—';
        let n = Number(ts);
        if (!isFinite(n) || n <= 0) return '—';
        if (n < 1e12) n = n * 1000;
        const d = new Date(n);
        const p = function (x) { return String(x).padStart(2, '0'); };
        return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' +
            p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
    },

    ago(ts) {
        if (!ts) return '—';
        let n = Number(ts);
        if (!isFinite(n) || n <= 0) return '—';
        if (n > 1e12) n = n / 1000;
        let diff = Math.floor(Date.now() / 1000) - n;
        if (diff < 0) diff = 0;
        if (diff < 60) return diff + 's 前';
        if (diff < 3600) return Math.floor(diff / 60) + 'm 前';
        if (diff < 86400) return Math.floor(diff / 3600) + 'h 前';
        return Math.floor(diff / 86400) + 'd 前';
    },

    daysLeft(ts) {
        if (!ts) return '—';
        let n = Number(ts);
        if (!isFinite(n) || n <= 0) return '—';
        if (n > 1e12) n = n / 1000;
        const d = Math.floor((n - Date.now() / 1000) / 86400);
        return d > 0 ? d + ' 天' : '已过期';
    },

    shortHost(url) {
        return String(url || '').replace(/^https?:\/\//i, '').replace(/\/+$/, '');
    },

    /* initNav 侧栏初始化：
       1. 工具分组的折叠状态记在本地，刷新后保持；
       2. 工具入口是独立 URL（/tool/xxx），按 pathname 高亮当前工具，
          并在进入某个工具时自动展开它所在的分组。 */
    initNav() {
        const KEY = 'wm.nav.collapsed';
        let collapsed = [];
        try { collapsed = JSON.parse(localStorage.getItem(KEY) || '[]') || []; } catch (e) { collapsed = []; }

        const groups = document.querySelectorAll('.nav-sub');
        if (!groups.length) return;

        function save() {
            const list = [];
            groups.forEach(function (g) { if (g.classList.contains('collapsed')) list.push(g.getAttribute('data-sub')); });
            try { localStorage.setItem(KEY, JSON.stringify(list)); } catch (e) { }
        }

        groups.forEach(function (g) {
            const name = g.getAttribute('data-sub');
            if (collapsed.indexOf(name) !== -1) g.classList.add('collapsed');
            const head = g.querySelector('[data-toggle]');
            if (!head) return;
            head.addEventListener('click', function () {
                g.classList.toggle('collapsed');
                save();
            });
        });

        // 当前工具高亮：按 pathname 精确匹配（去掉尾斜杠）
        const path = location.pathname.replace(/\/+$/, '');
        document.querySelectorAll('[data-nav-match]').forEach(function (a) {
            const href = (a.getAttribute('href') || '').replace(/\/+$/, '');
            if (href !== path) return;
            a.classList.add('on');
            const sub = a.closest('.nav-sub');
            if (sub && sub.classList.contains('collapsed')) {
                sub.classList.remove('collapsed');
                save();
            }
        });
    }
};

window.UI = UI;

/* -------------------------------------------------------------------------- */

document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
        // Bootstrap 弹窗在上层时，交给弹窗自己处理，避免把底层抽屉关掉
        if (document.querySelector('.modal.show')) return;

        const confirmMask = document.getElementById('uiConfirmMask');
        if (confirmMask && confirmMask.classList.contains('open')) {
            UI.closeConfirm();
            return;
        }
        UI.closeDrawers();
        return;
    }

    if (e.key === '/' && !document.querySelector('.drawer.open') && !document.querySelector('.modal.show') &&
        !/input|textarea|select/i.test((document.activeElement && document.activeElement.tagName) || '')) {
        const input = document.querySelector('.top-search input');
        if (input) { e.preventDefault(); input.focus(); }
        return;
    }

    if (e.key === 'Tab') {
        if (document.querySelector('.modal.show')) return;

        const drawer = document.querySelector('.drawer.open');
        if (!drawer) return;

        const items = drawer.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])');
        if (items.length === 0) { e.preventDefault(); drawer.focus(); return; }

        const first = items[0];
        const last = items[items.length - 1];
        if (document.activeElement === drawer) {
            e.preventDefault();
            (e.shiftKey ? last : first).focus();
        } else if (!drawer.contains(document.activeElement)) {
            e.preventDefault();
            first.focus();
        } else if (e.shiftKey && document.activeElement === first) {
            e.preventDefault();
            last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault();
            first.focus();
        }
    }
});

document.addEventListener('DOMContentLoaded', function () {
    const accent = document.documentElement.getAttribute('data-accent') || 'indigo';
    document.querySelectorAll('.accent-switch button').forEach(function (b) {
        b.classList.toggle('on', b.getAttribute('data-accent') === accent);
    });
    UI.setDensity(document.documentElement.getAttribute('data-density') || 'cozy');
    UI.initNav();
    // 全局关键词配置体积很小，首屏就拉一次，打开「全局设置」/「监测设置」时直接可用
    GlobalSet.keywordGet();
    // 弹窗每次打开都刷新一次：另一处刚改完（例如站点设置里改了全局词库）时不会看到旧数据
    ['globalSetModal', 'setAlertModal'].forEach(function (id) {
        const el = document.getElementById(id);
        if (!el) return;
        el.addEventListener('show.bs.modal', function () { GlobalSet.keywordGet(true); });
    });

    // 所有页面统一初始化侧栏/顶栏徽标，避免只有首页/站点页才有数字
    new Utils().AjaxGet('/api/nav/counts', function (data) {
        if (data.code !== 0 || !data.data) return;
        const d = data.data;
        UI.setSiteCount(d.sites || 0);
        UI.setAlertBadge(d.unread || 0);
        UI.setProbeStatus(d.probeOnline || 0, d.probeTotal || 0);
    });
});

/* -------------------------------------------------------------------------- */

/*
 * ECharts 按需加载：图表库约 1MB，只在打开站点详情并需要绘图时加载，
 * 不参与首页首屏，避免阻塞 Vue 挂载与接口请求。
 */
let echartsLoading = null;

function loadECharts() {
    if (window.echarts) return Promise.resolve(window.echarts);
    if (!echartsLoading) {
        echartsLoading = new Promise(function (resolve, reject) {
            const s = document.createElement('script');
            s.src = '/static/js/echarts.min.js?v=5.4.3';
            s.async = true;
            s.onload = function () {
                if (window.echarts) resolve(window.echarts);
                else reject(new Error('ECharts 未就绪'));
            };
            s.onerror = function () {
                echartsLoading = null;
                reject(new Error('ECharts 加载失败'));
            };
            document.head.appendChild(s);
        });
    }
    return echartsLoading;
}

function newSiteDetail() {
    return {
        hostId: '', host: '', tab: 'overview',
        info: null, infoLoading: false, refreshingInfo: false,
        certChecking: false,
        points: [], pointLoading: false, newPoint: '',
        urls: null, urlLoading: false, urlFilter: '',
        urlScanning: false, urlScanTimer: null,
        logs: [], logDays: [], logDay: '', logLoading: false,
        // 系统日志：对照组/Ping 基线异常等（不参与报警），单独一栏展示「连续第 N 次」
        systemLogs: [], sysLogDays: [], sysLogDay: '', sysLogLoading: false,
        chart: null, chartData: [], contrastData: [], chartLoading: false, chartSeq: 0,
        chartPreset: 'hour', chartStart: '', chartEnd: '', chartStartAt: '', chartEndAt: '',
        chartGranularity: 'raw', chartMeta: null, chartMetrics: null,
        chartHover: null,
        stat: { count: 0, avg: 0, p95: 0, max: 0 },

        openAt: function (hostId, host) {
            this.hostId = hostId;
            this.host = host || '';
            this.tab = 'overview';
            this.info = null;
            this.points = [];
            this.urls = null;
            this.urlScanning = false;
            clearTimeout(this.urlScanTimer);
            this.urlScanTimer = null;
            this.logs = [];
            this.logDays = [];
            this.logDay = '';
            this.chartData = [];
            this.contrastData = [];
            this.chartSeq++;
            this.stat = { count: 0, avg: 0, p95: 0, max: 0 };
            this.chartPreset = 'hour';
            const now = new Date();
            const from = new Date(now.getTime() - 3600 * 1000);
            this.chartStart = this.dateStr(from);
            this.chartEnd = this.dateStr(now);
            this.chartStartAt = this.dateTimeStr(from);
            this.chartEndAt = this.dateTimeStr(now);
            this.chartGranularity = 'raw';
            this.chartMeta = null;
            this.chartMetrics = null;
            this.chartHover = null;
            this.hideChartHover();
            this.refreshingInfo = false;
            this.certChecking = false;
            UI.openDrawer('siteDrawer');

            const body = document.querySelector('#siteDrawer .drawer-body');
            if (body) body.scrollTop = 0;

            this.loadInfo();
            this.loadLogDays();
            this.loadChart();
        },

        close: function () {
            clearTimeout(this.urlScanTimer);
            this.urlScanTimer = null;
            UI.closeDrawers();
        },

        copy: function (text) { UI.copy(text); },

        shortHost: function () { return UI.shortHost(this.host); },

        fmtDay: function (day) {
            const s = String(day || '');
            if (s.length === 8) return s.slice(0, 4) + '-' + s.slice(4, 6) + '-' + s.slice(6, 8);
            return s || '—';
        },

        loadInfo: function () {
            const self = this;
            if (!this.hostId) return;
            this.infoLoading = true;
            new Utils().AjaxGet('/api/website/info/' + this.hostId, function (data) {
                self.infoLoading = false;
                if (data.code === 0) {
                    self.info = data.data;
                    self.host = data.data.base.host;
                    if (self.chartData.length) {
                        setTimeout(function () { self.renderChart(); }, 30);
                    }
                } else {
                    UI.toast(data.msg || '获取站点信息失败');
                }
            });
        },

        refreshInfo: function () {
            const self = this;
            if (!this.hostId || !this.info || this.refreshingInfo) return;

            this.refreshingInfo = true;
            UI.toast('正在重新采集站点信息，请稍候…');
            new Utils().AjaxGet('/api/website/info/refresh?host=' + encodeURIComponent(this.host) + '&id=' + this.hostId, function (data) {
                self.refreshingInfo = false;
                if (data.code === 0) { self.loadInfo(); UI.toast('采集完成'); }
                else { UI.toast(data.msg || '采集失败'); }
            }, function () {
                self.refreshingInfo = false;
                UI.toast('采集失败，请检查网络后重试');
            });
        },

        /* ---------------- SSL 证书卡 ---------------- */

        // 证书阈值（站点「监测设置」里的证书到期阈值）
        certLimit: function () {
            return this.info && this.info.alarmRule && this.info.alarmRule.SSLCertificateExpire
                ? Number(this.info.alarmRule.SSLCertificateExpire) : 14;
        },

        // 证书状态对象（后端 /api/website/info 已把探针样本与采集详情合并好）
        certData: function () {
            return this.info && this.info.cert ? this.info.cert : null;
        },

        // 证书剩余天数：优先用接口合并后的证书状态（探针或采集），再退回图表最新样本
        certDays: function () {
            const c = this.certData();
            if (c && c.source === 'probe' && c.status !== 'unchecked' && typeof c.days === 'number') {
                return Number(c.days);
            }
            if (c && c.notAfter) return Math.floor((Number(c.notAfter) - Date.now() / 1000) / 86400);
            if (this.chartMetrics && this.chartMetrics.tlsVersion) {
                return Number(this.chartMetrics.certDays);
            }
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            if (s && s.notAfter) return Math.floor((Number(s.notAfter) - Date.now() / 1000) / 86400);
            return null;
        },

        certState: function () {
            if (!/^https:/i.test(this.host || '')) return 'nohttps';
            const days = this.certDays();
            if (days === null) return 'unchecked';
            if (days < 0) return 'expired';
            if (days <= this.certLimit()) return 'warn';
            return 'ok';
        },

        certStateText: function () {
            const st = this.certState();
            if (st === 'nohttps') return '无 HTTPS';
            if (st === 'unchecked') return '未检测';
            if (st === 'expired') return '已过期';
            if (st === 'warn') return '临期';
            return '正常';
        },

        certBadgeClass: function () {
            const st = this.certState();
            if (st === 'expired') return 'danger';
            if (st === 'warn') return 'warn';
            if (st === 'ok') return 'ok';
            return 'neutral';
        },

        certDaysText: function () {
            const d = this.certDays();
            if (d === null) return '—';
            if (d < 0) return '已过期 ' + Math.abs(d) + ' 天';
            return d + ' 天';
        },

        certNotAfterText: function () {
            const c = this.certData();
            if (c && c.notAfter) return UI.fmtTime(c.notAfter).slice(0, 10);
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            if (!s || !s.notAfter) return '—';
            return UI.fmtTime(s.notAfter).slice(0, 10);
        },

        certIssuerText: function () {
            const c = this.certData();
            if (c && c.issuer) return c.issuer;
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            return s && s.issuer ? s.issuer : '—';
        },

        certTLSText: function () {
            const c = this.certData();
            if (c && c.tlsVersion) return c.tlsVersion;
            if (this.chartMetrics && this.chartMetrics.tlsVersion) return this.chartMetrics.tlsVersion;
            return '—';
        },

        certCheckedText: function () {
            const c = this.certData();
            if (c && c.checkedAt) return UI.fmtTime(c.checkedAt) + (c.source === 'probe' ? '（探针）' : '（采集）');
            if (this.chartMetrics && this.chartMetrics.tlsVersion) return '探针最近上报';
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            if (s && this.info.info.collectedAt) return UI.fmtTime(this.info.info.collectedAt);
            return '—';
        },

        // 进度条：有完整有效期时按「剩余/总有效期」画，否则按剩余天数/90 天估算
        certPercent: function () {
            const c = this.certData();
            if (c && typeof c.days === 'number' && c.status !== 'unchecked') {
                return Math.max(0, Math.min(100, c.days / 90 * 100));
            }
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            if (s && s.notBefore && s.notAfter && s.notAfter > s.notBefore) {
                const ratio = (Number(s.notAfter) - Date.now() / 1000) / (Number(s.notAfter) - Number(s.notBefore));
                return Math.max(0, Math.min(100, ratio * 100));
            }
            const days = this.certDays();
            if (days === null) return 0;
            return Math.max(0, Math.min(100, days / 90 * 100));
        },

        // 立即检测：只重新 TLS 握手读证书并回写采集详情，不跑完整站点采集
        checkCert: function () {
            const self = this;
            if (!this.hostId || this.certChecking) return;

            this.certChecking = true;
            new Utils().AjaxPost('/api/cert/check/' + this.hostId, {}, function (data) {
                self.certChecking = false;
                if (data.code === 0) {
                    UI.toast('证书检测完成');
                    self.loadInfo();
                    self.loadChart();
                } else {
                    UI.toast(data.msg || '证书检测失败');
                }
            }, function () {
                self.certChecking = false;
                UI.toast('证书检测失败，请检查网络后重试');
            });
        },

        switchTab: function (tab) {
            this.tab = tab;

            const body = document.querySelector('#siteDrawer .drawer-body');
            if (body) body.scrollTop = 0;

            if (tab === 'points') this.loadPoints();
            if (tab === 'urls') { this.loadUrls(); this.checkUrlScan(); }
            if (tab === 'logs') this.loadLogs();
            if (tab === 'syslog') this.loadSystemLogs();
            if (tab === 'overview' && this.chart) {
                const self = this;
                setTimeout(function () {
                    try { self.chart.resize(); } catch (e) { console.warn('ECharts resize 失败', e); }
                }, 30);
            }
        },

        loadPoints: function () {
            const self = this;
            this.pointLoading = true;
            new Utils().AjaxGet('/api/website/point/list/' + this.hostId, function (data) {
                self.pointLoading = false;
                if (data.code === 0) {
                    self.points = (data.data && data.data.url) ? data.data.url : [];
                } else {
                    self.points = [];
                }
            });
        },

        addPoint: function () {
            const self = this;
            const uri = (this.newPoint || '').trim();
            if (!uri) { UI.toast('请输入要监测的 URI'); return; }
            new Utils().AjaxPost('/api/website/point/add/' + this.hostId, { uri: uri }, function (data) {
                UI.toast(data.msg || '');
                if (data.code === 0) { self.newPoint = ''; self.loadPoints(); }
            });
        },

        delPoint: function (uri) {
            const self = this;
            UI.confirm('删除监测点', '将从轮询中移除：' + uri, function () {
                new Utils().AjaxPost('/api/website/point/del/' + self.hostId, { uri: uri }, function (data) {
                    UI.toast(data.msg || '');
                    if (data.code === 0) self.loadPoints();
                });
            }, true);
        },

        loadUrls: function () {
            const self = this;
            this.urlLoading = true;
            new Utils().AjaxGet('/api/website/urls/' + this.hostId, function (data) {
                self.urlLoading = false;
                self.urls = data.code === 0 ? data.data : null;
            });
        },

        // checkUrlScan 检查站点是否正在采集（定时扫描或别的页面触发），
        // 正在采集时按钮直接进入「采集中」并继续轮询，避免用户误以为已完成。
        checkUrlScan: function () {
            const self = this;
            if (!this.hostId) return;
            new Utils().AjaxGet('/api/website/url/status/' + this.hostId, function (data) {
                if (data.code !== 0) return;
                const st = data.data || {};
                if (!st.running) return;
                self.urlScanning = true;
                self.pollUrlScan();
            });
        },

        rescanUrls: function () {
            const self = this;
            if (this.urlScanning || !this.hostId) return;

            // 先切到「采集中」，请求失败再还原，避免采集接口稍慢时按钮无反馈
            this.urlScanning = true;
            new Utils().AjaxPost('/api/website/url/rescan/' + this.hostId, {}, function (data) {
                if (data.code !== 0) {
                    self.urlScanning = false;
                    UI.toast(data.msg || '开始采集失败');
                    return;
                }
                UI.toast(data.msg || '已开始采集');
                self.pollUrlScan();
            }, function () {
                self.urlScanning = false;
                UI.toast('开始采集失败，请稍后重试');
            });
        },

        pollUrlScan: function () {
            const self = this;
            clearTimeout(this.urlScanTimer);
            this.urlScanTimer = setTimeout(function () {
                new Utils().AjaxGet('/api/website/url/status/' + self.hostId, function (data) {
                    if (data.code !== 0) {
                        self.urlScanning = false;
                        return;
                    }
                    const st = data.data || {};
                    if (st.running) {
                        self.urlScanning = true;
                        self.pollUrlScan();
                        return;
                    }
                    self.urlScanning = false;
                    self.loadUrls();
                    if (st.error) UI.toast('采集结束，但有异常：' + st.error);
                    else UI.toast('采集完成');
                }, function () {
                    self.urlScanning = false;
                });
            }, 1200);
        },

        delUrl: function (u) {
            const self = this;
            UI.confirm('删除采集 URL', '删除后将从随机监测池中移除：' + u + '（重新采集可能再次收录）', function () {
                new Utils().AjaxPost('/api/website/url/del/' + self.hostId, { url: u }, function (data) {
                    UI.toast(data.msg || '');
                    if (data.code === 0) self.loadUrls();
                });
            }, true);
        },

        loadLogDays: function () {
            const self = this;
            new Utils().AjaxGet('/api/website/log/list/' + this.hostId, function (data) {
                if (data.code !== 0) return;
                self.logDays = data.data || [];
                if (!self.logDay) self.logDay = self.logDays[0] || '';
            });
        },

        loadLogs: function () {
            const self = this;
            const load = function () {
                self.logDay = self.logDay || self.logDays[0] || '';
                self.logLoading = true;
                new Utils().AjaxGet('/api/website/log/' + self.hostId + (self.logDay ? ('?day=' + self.logDay) : ''), function (data) {
                    self.logLoading = false;
                    self.logs = data.code === 0 ? (data.data || []) : [];
                });
            };

            if (this.logDays.length === 0) {
                new Utils().AjaxGet('/api/website/log/list/' + this.hostId, function (data) {
                    if (data.code === 0) self.logDays = data.data || [];
                    load();
                });
                return;
            }
            load();
        },

        changeLogDay: function (day) {
            this.logDay = day;
            this.loadLogs();
        },

        /* ---------------- 系统日志（对照组/Ping 基线异常） ---------------- */

        loadSystemLogs: function () {
            const self = this;
            const load = function () {
                self.sysLogDay = self.sysLogDay || self.sysLogDays[0] || self.logDays[0] || '';
                self.sysLogLoading = true;
                new Utils().AjaxGet('/api/website/syslog/' + self.hostId +
                    (self.sysLogDay ? ('?day=' + self.sysLogDay) : ''), function (data) {
                    self.sysLogLoading = false;
                    self.systemLogs = data.code === 0 ? (data.data || []) : [];
                });
            };

            if (this.sysLogDays.length === 0 && this.logDays.length > 0) {
                this.sysLogDays = this.logDays.slice();
            }
            if (this.sysLogDays.length === 0) {
                new Utils().AjaxGet('/api/website/log/list/' + this.hostId, function (data) {
                    if (data.code === 0) {
                        self.sysLogDays = data.data || [];
                        self.logDays = self.sysLogDays.slice();
                    }
                    load();
                });
                return;
            }
            load();
        },

        changeSysLogDay: function (day) {
            this.sysLogDay = day;
            this.loadSystemLogs();
        },

        // sysLogClass 异常用警示色，恢复用 ok 色
        sysLogClass: function (item) {
            if (!item) return 'neutral';
            if (item.recovery) return 'ok';
            return item.streak >= 3 ? 'danger' : 'warn';
        },

        sysLogText: function (item) {
            if (!item) return '';
            if (item.recovery) return '恢复';
            return item.streak > 0 ? ('连续 ' + item.streak + ' 次') : '异常';
        },

        sysLogTime: function (item) {
            if (!item) return '';
            const ts = Number(item.timeUnix || 0);
            if (ts > 0) return UI.fmtTime(ts);
            return item.time || '';
        },

        dnsText: function () {
            const d = this.info && this.info.info ? this.info.info.DNS : null;
            return d && d.ips && d.ips.length ? d.ips.join(', ') : '—';
        },

        cnameText: function () {
            const d = this.info && this.info.info ? this.info.info.DNS : null;
            return d && d.cname ? d.cname : '—';
        },

        sslText: function () {
            const s = this.info && this.info.info ? this.info.info.SSLCertificateInfo : null;
            if (!s || !s.notAfter) return '—';
            return UI.fmtTime(s.notAfter).slice(0, 10) + ' · ' + UI.daysLeft(s.notAfter);
        },

        ipcText: function () {
            const i = this.info && this.info.info ? this.info.info.IPC : null;
            if (!i) return '—';
            return i.ipc || i.company || '—';
        },

        serverText: function () {
            const i = this.info && this.info.info ? this.info.info : null;
            return i && i.server ? i.server : '—';
        },

        titleText: function () {
            const i = this.info && this.info.info ? this.info.info : null;
            return i && i.title ? i.title : '—';
        },

        filteredUrls: function () {
            if (!this.urls || !this.urls.allUri) return [];
            const kw = (this.urlFilter || '').toLowerCase();
            const list = kw ? this.urls.allUri.filter(function (u) { return u.toLowerCase().indexOf(kw) !== -1; }) : this.urls.allUri;
            return list.slice(0, 200);
        },

        // logTime 日志时间：新日志带 timeUnix，按浏览器本地时区渲染；老日志回退 Time 字符串
        logTime: function (l) {
            const ts = l ? Number(l.timeUnix || 0) : 0;
            if (ts > 0) return UI.fmtTime(ts);
            return l ? (l.Time || '') : '';
        },

        // logUri 日志里的监测地址：Health 阶段显示“站点首页/路径”，
        // Random / Point 阶段显示具体 URL，才能定位是哪条链接出了问题。
        logUri: function (l) {
            const uri = (l && l.Uri) || "";
            if (!uri) return "—";
            const type = (l && l.UriType) || "";
            if (type === "Health") {
                try {
                    const u = new URL(uri);
                    let host = "";
                    try { host = new URL(this.host || "").host; } catch (e) { }
                    const path = (u.pathname || "/") + (u.search || "");
                    if (!host || u.host === host) {
                        return path === "/" ? "站点首页" : path;
                    }
                } catch (e) { }
            }
            return uri;
        },

        urlTotal: function () {
            return this.urls && this.urls.allUri ? this.urls.allUri.length : 0;
        },

        loadChart: function () {
            const self = this;
            if (!this.hostId) return;

            this.chartLoading = true;
            this.chartHover = null;
            this.hideChartHover();
            const seq = ++this.chartSeq;
            const startParam = this.chartStartAt || this.chartStart;
            const endParam = this.chartEndAt || this.chartEnd;
            const q = '?start=' + encodeURIComponent(startParam) +
                '&end=' + encodeURIComponent(endParam) +
                '&uri=Health&granularity=' + encodeURIComponent(this.chartGranularity);

            new Utils().AjaxGet('/api/website/chart/' + this.hostId + q, function (res) {
                if (seq !== self.chartSeq) return;
                self.chartLoading = false;
                if (res.code !== 0) {
                    self.chartData = [];
                    self.contrastData = [];
                    self.chartMetrics = null;
                    self.stat = { count: 0, avg: 0, p95: 0, max: 0 };
                    UI.toast(res.msg || '图表加载失败');
                    return;
                }

                const d = res.data;
                if (Array.isArray(d)) { // 兼容旧接口
                    self.chartData = d;
                    self.contrastData = [];
                    self.chartMetrics = null;
                    self.calcStat();
                } else {
                    self.chartData = (d && d.list) ? d.list : [];
                    self.contrastData = (d && d.contrastList) ? d.contrastList : [];
                    self.chartMetrics = (d && d.metrics) ? d.metrics : null;
                    self.stat = (d && d.stat) ? d.stat : { count: 0, avg: 0, p95: 0, max: 0 };
                    self.chartMeta = {
                        start: (d && d.start) || self.chartStart,
                        end: (d && d.end) || self.chartEnd,
                        granularity: (d && d.granularity) || self.chartGranularity,
                        days: (d && d.days) || 1,
                    };
                    if (d && d.granularity) self.chartGranularity = d.granularity;
                }
                setTimeout(function () { self.renderChart(); }, 30);
            }, function () {
                if (seq !== self.chartSeq) return;
                self.chartLoading = false;
                self.chartData = [];
                self.contrastData = [];
                self.chartMetrics = null;
                self.stat = { count: 0, avg: 0, p95: 0, max: 0 };
                UI.toast('图表加载失败，请检查网络后重试');
            });
        },

        todayStr: function () {
            return this.dateStr(new Date());
        },

        dateStr: function (d) {
            const p = function (n) { return String(n).padStart(2, '0'); };
            return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate());
        },

        dateTimeStr: function (d) {
            const p = function (n) { return String(n).padStart(2, '0'); };
            return this.dateStr(d) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
        },

        shiftDay: function (dayStr, offset) {
            const parts = String(dayStr || '').split('-');
            if (parts.length !== 3) return this.todayStr();
            const d = new Date(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
            d.setDate(d.getDate() + offset);
            return this.dateStr(d);
        },

        setChartPreset: function (preset) {
            const today = this.todayStr();
            let start = today;
            let end = today;
            let granularity = 'raw';

            this.chartStartAt = '';
            this.chartEndAt = '';

            if (preset === 'hour') {
                const now = new Date();
                const from = new Date(now.getTime() - 3600 * 1000);
                start = this.dateStr(from);
                end = this.dateStr(now);
                this.chartStartAt = this.dateTimeStr(from);
                this.chartEndAt = this.dateTimeStr(now);
                granularity = 'raw';
            } else if (preset === 'week') {
                start = this.shiftDay(today, -6);
                granularity = 'hour';
            } else if (preset === 'month') {
                start = this.shiftDay(today, -29);
                granularity = 'day';
            } else if (preset === 'year') {
                start = this.shiftDay(today, -364);
                granularity = 'month';
            }

            this.chartPreset = preset;
            this.chartStart = start;
            this.chartEnd = end;
            this.chartGranularity = granularity;
            this.loadChart();
        },

        autoChartGranularity: function (days) {
            if (days <= 1) return 'raw';
            if (days <= 2) return 'hour';
            if (days <= 60) return 'day';
            if (days <= 180) return 'week';
            return 'month';
        },

        applyChartRange: function () {
            if (!this.chartStart || !this.chartEnd) {
                UI.toast('请选择开始和结束日期');
                return;
            }
            if (this.chartStart > this.chartEnd) {
                UI.toast('开始日期不能晚于结束日期');
                return;
            }

            const s = new Date(this.chartStart + 'T00:00:00');
            const e = new Date(this.chartEnd + 'T00:00:00');
            const days = Math.floor((e - s) / 86400000) + 1;
            if (!isFinite(days) || days < 1) {
                UI.toast('日期范围不正确');
                return;
            }
            if (days > 366) {
                UI.toast('查询范围最多 366 天');
                return;
            }

            this.chartPreset = 'custom';
            this.chartStartAt = '';
            this.chartEndAt = '';
            this.chartGranularity = this.autoChartGranularity(days);
            this.loadChart();
        },

        chartRangeText: function () {
            const m = this.chartMeta;
            let s = (m && m.start) || this.chartStart;
            let e = (m && m.end) || this.chartEnd;
            if (!s) return '';
            if (s === e) return s;

            // 同一天的精确时间范围：省略秒和重复日期
            if (s.length >= 16 && e.length >= 16 && s.slice(0, 10) === e.slice(0, 10)) {
                return s.slice(0, 10) + ' ' + s.slice(11, 16) + ' ~ ' + e.slice(11, 16);
            }
            if (s.length >= 16) s = s.slice(0, 16);
            if (e.length >= 16) e = e.slice(0, 16);
            return s + ' ~ ' + e;
        },

        chartGranularityText: function () {
            const g = (this.chartMeta && this.chartMeta.granularity) || this.chartGranularity;
            const map = {
                raw: '原始采样',
                hour: '每小时峰值',
                day: '每日峰值',
                week: '每周峰值',
                month: '每月峰值'
            };
            return map[g] || '';
        },

        sizeText: function (bytes) {
            const n = Number(bytes) || 0;
            if (n >= 1024 * 1024) return (n / 1024 / 1024).toFixed(1) + ' MB';
            if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
            return n + ' B';
        },

        chartTimeText: function (ts) {
            const d = new Date(Number(ts));
            const pad = function (x) { return String(x).padStart(2, '0'); };
            const date = d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate());
            const g = (this.chartMeta && this.chartMeta.granularity) || this.chartGranularity;

            if (g === 'day' || g === 'week' || g === 'month') {
                return date;
            }

            let time = pad(d.getHours()) + ':' + pad(d.getMinutes());
            if (g === 'raw') time += ':' + pad(d.getSeconds());
            return date + ' ' + time;
        },

        // 离指针最近的一条真实采样值，用于浮层里的站点/对照组数值
        nearestMs: function (list, ts) {
            if (!list || list.length === 0 || !isFinite(ts)) return null;

            let lo = 0;
            let hi = list.length - 1;
            while (lo < hi) {
                const mid = (lo + hi) >> 1;
                if (list[mid][0] < ts) lo = mid + 1;
                else hi = mid;
            }

            let best = list[lo];
            if (lo > 0 && Math.abs(list[lo - 1][0] - ts) < Math.abs(best[0] - ts)) {
                best = list[lo - 1];
            }
            return best ? best[1] : null;
        },

        hideChartHover: function () {
            ['siteChartHover', 'siteChartCrossV', 'siteChartCrossH'].forEach(function (id) {
                const el = document.getElementById(id);
                if (el) el.style.display = 'none';
            });
        },

        // 直接改 DOM，避免 mousemove 触发整个页面重渲染
        updateChartHover: function (h) {
            if (!h) { this.hideChartHover(); return; }

            const tip = document.getElementById('siteChartHover');
            const cv = document.getElementById('siteChartCrossV');
            const ch = document.getElementById('siteChartCrossH');
            if (!tip || !cv || !ch) return;

            const siteMs = this.nearestMs(this.chartData, h.x);
            const contrastMs = this.nearestMs(this.contrastData, h.x);

            let html = '<div class="t">' + this.chartTimeText(h.x) + '</div>';
            html += '<div>指针 <b>' + Math.round(h.y) + '</b> ms</div>';
            if (siteMs != null) html += '<div>站点 <b>' + siteMs + '</b> ms</div>';
            if (contrastMs != null) html += '<div class="c">对照组 <b>' + contrastMs + '</b> ms</div>';
            tip.innerHTML = html;

            const gap = 14;
            const w = 168;
            const ht = 88;
            let x = h.cx + gap;
            let y = h.cy + gap;
            if (x + w > window.innerWidth - 8) x = h.cx - w - gap;
            if (y + ht > window.innerHeight - 8) y = h.cy - ht - gap;

            tip.style.left = Math.max(8, x) + 'px';
            tip.style.top = Math.max(8, y) + 'px';
            tip.style.display = 'block';

            cv.style.left = h.cx + 'px';
            cv.style.top = h.gy + 'px';
            cv.style.height = h.gh + 'px';
            cv.style.display = 'block';

            ch.style.left = h.gx + 'px';
            ch.style.top = h.cy + 'px';
            ch.style.width = h.gw + 'px';
            ch.style.display = 'block';
        },

        calcStat: function () {
            const arr = this.chartData.map(function (v) { return v[1]; }).filter(function (v) { return typeof v === 'number'; });
            if (arr.length === 0) { this.stat = { count: 0, avg: 0, p95: 0, max: 0 }; return; }
            const sorted = arr.slice().sort(function (a, b) { return a - b; });
            let sum = 0;
            for (let i = 0; i < arr.length; i++) sum += arr[i];
            const idx = Math.min(sorted.length - 1, Math.floor(sorted.length * 0.95));
            this.stat = {
                count: arr.length,
                avg: Math.round(sum / arr.length),
                p95: Math.round(sorted[idx]),
                max: Math.round(sorted[sorted.length - 1])
            };
        },

        renderChart: function (retry) {
            if (this.chartData.length === 0 && this.contrastData.length === 0) return;
            const el = document.getElementById('siteChart');
            if (!el) {
                // chart-box 由 v-if 控制，数据刚写入时 DOM 可能还没更新，短暂重试
                if ((retry || 0) < 20) {
                    const self = this;
                    setTimeout(function () { self.renderChart((retry || 0) + 1); }, 50);
                }
                return;
            }
            if (!window.echarts) {
                const self = this;
                loadECharts().then(function () {
                    self.renderChart();
                }).catch(function () {
                    UI.toast('图表组件加载失败，请检查网络后重试');
                });
                return;
            }
            const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim() || '#4F46E5';
            if (this.chart && this.chart.getDom() !== el) {
                this.chart.dispose();
                this.chart = null;
                this._wmHoverBound = false;
            }
            if (!this.chart) {
                const instance = echarts.init(el, '', { renderer: 'canvas' });
                // 不要把这个实例交给 Vue 的响应式系统：ECharts 内部对象被 Proxy 包装后，
                // resize / setOption 时会报 getAxis、type 等 TypeError。
                this.chart = (typeof Vue !== 'undefined' && Vue.markRaw) ? Vue.markRaw(instance) : instance;
                this._wmHoverBound = false;
            }
            const threshold = this.info && this.info.alarmRule ? Number(this.info.alarmRule.websiteSlowResponseTime) : 0;
            const siteSeries = {
                name: '响应时间',
                type: 'line',
                smooth: false,
                symbol: 'none',
                data: this.chartData,
                lineStyle: { width: 1.6, color: accent },
                areaStyle: { color: accent, opacity: .06 },
                emphasis: { disabled: true }
            };
            if (threshold > 0) {
                siteSeries.markLine = {
                    silent: true, symbol: 'none', animation: false,
                    lineStyle: { color: '#C9C9D1', type: 'dashed' },
                    label: { formatter: '阈值 ' + threshold + 'ms', color: '#93939E', fontSize: 10, position: 'insideEndTop' },
                    data: [{ yAxis: threshold }]
                };
            }

            const seriesList = [siteSeries];
            if (this.contrastData.length) {
                seriesList.push({
                    name: '对照组',
                    type: 'line',
                    smooth: false,
                    symbol: 'none',
                    data: this.contrastData,
                    lineStyle: { width: 1.2, color: '#0EA5E9' },
                    emphasis: { disabled: true }
                });
            }
            const chartSelf = this;

            // 记录鼠标在绘图区内的数据坐标，tooltip 用它显示指针处的 X/Y
            if (!this.chart._wmHoverBound) {
                this.chart._wmHoverBound = true;
                const chart = this.chart;
                chart.getZr().on('mousemove', function (e) {
                    const pt = [e.offsetX, e.offsetY];
                    const model = chart.getModel();
                    if (!model) return;
                    const gridComp = model.getComponent('grid');
                    if (!gridComp || !gridComp.coordinateSystem) return;

                    const rect = gridComp.coordinateSystem.getRect();
                    if (pt[0] < rect.x || pt[0] > rect.x + rect.width ||
                        pt[1] < rect.y || pt[1] > rect.y + rect.height) {
                        chartSelf.chartHover = null;
                        chartSelf.hideChartHover();
                        return;
                    }

                    const d = chart.convertFromPixel({ gridIndex: 0 }, pt);
                    if (d && d.length >= 2 && isFinite(d[0]) && isFinite(d[1])) {
                        const cr = chart.getDom().getBoundingClientRect();
                        const cx = e.event && typeof e.event.clientX === 'number' ? e.event.clientX : cr.left + pt[0];
                        const cy = e.event && typeof e.event.clientY === 'number' ? e.event.clientY : cr.top + pt[1];
                        chartSelf.chartHover = {
                            x: d[0],
                            y: d[1],
                            cx: cx,
                            cy: cy,
                            gx: cr.left + rect.x,
                            gy: cr.top + rect.y,
                            gw: rect.width,
                            gh: rect.height
                        };
                        chartSelf.updateChartHover(chartSelf.chartHover);
                    }
                });
                chart.getZr().on('globalout', function () {
                    chartSelf.chartHover = null;
                    chartSelf.hideChartHover();
                });
                chart.getDom().addEventListener('mouseleave', function () {
                    chartSelf.chartHover = null;
                    chartSelf.hideChartHover();
                });
            }

            try {
                this.chart.setOption({
                    animation: false,
                    grid: { left: 6, right: 14, top: 18, bottom: 22, containLabel: true },
                    xAxis: {
                        type: 'time', boundaryGap: false,
                        axisLine: { show: false }, axisTick: { show: false },
                        axisLabel: { color: '#93939E', fontSize: 10, hideOverlap: true },
                        splitLine: { show: false }
                    },
                    yAxis: {
                        type: 'value',
                        axisLine: { show: false }, axisTick: { show: false },
                        axisLabel: { color: '#93939E', fontSize: 10 },
                        splitLine: { lineStyle: { color: '#F0F0F2', type: 'dashed' } }
                    },
                    series: seriesList
                }, true);
            } catch (err) {
                // 图表异常不能影响其他页面交互（例如创建监测弹窗），
                // 丢弃坏实例，下次数据加载时重建。
                console.warn('ECharts 渲染失败，已重置图表实例', err);
                try { this.chart.dispose(); } catch (e) { }
                this.chart = null;
                this._wmHoverBound = false;
                return;
            }
            if (!this._resizeBound) {
                this._resizeBound = true;
                const self = this;
                window.addEventListener('resize', function () {
                    if (!self.chart) return;
                    try { self.chart.resize(); } catch (e) { console.warn('ECharts resize 失败', e); }
                });
            }
        },

        del: function () {
            const self = this;
            UI.confirm('删除站点监测', '将删除 ' + (this.host || '') + ' 的全部监测配置、采集 URL 与监测点，此操作不可撤销。', function () {
                new Utils().AjaxPost('/api/website/delete/' + self.hostId, {}, function (data) {
                    UI.toast(data.msg || '');
                    if (data.code === 0) {
                        UI.closeDrawers();
                        setTimeout(function () { location.reload(); }, 400);
                    }
                });
            }, true);
        }
    };
}

function newAlertDetail() {
    return {
        data: null,
        onChange: null,

        open: function (item, onChange) {
            this.data = item;
            this.onChange = onChange || null;
            UI.openDrawer('alertDrawer');
        },

        close: function () { UI.closeDrawers(); },

        copy: function () {
            if (!this.data) return;
            UI.copy(JSON.stringify(this.data, null, 2));
        },

        shortHost: function () {
            return this.data ? UI.shortHost(this.data.host) : '';
        },

        // 规范化时间戳按浏览器本地时区显示；老报警没有 timeUnix 时回退 date 字符串
        timeText: function () {
            if (!this.data) return '—';
            const ts = Number(this.data.timeUnix || 0);
            if (ts > 0) return UI.fmtTime(ts);
            return this.data.date || '—';
        },

        severity: function () {
            if (!this.data) return 'neutral';
            if (this.data.alertType === 'recovery') return 'ok';
            if (this.data.alertType === 'probe') return 'warn';
            if (this.data.alertType === 'keyword') return 'warn';
            if (this.data.alertType === 'timeout' || this.data.alertType === 'code' || this.data.alertType === 'err') return 'danger';
            return 'warn';
        },

        severityText: function () {
            if (!this.data) return '';
            const m = {
                timeout: '超时', code: '状态码', err: '请求失败',
                ssl: '证书', slow: '慢响应', probe: '探针', recovery: '恢复',
                keyword: '正文关键词',
            };
            return m[this.data.alertType] || (this.data.alertType || '异常');
        },

        // 报警信息文本颜色：慢响应/证书用警示色，超时/状态码/请求失败用危险色
        msgClass: function () {
            if (!this.data) return '';

            if (this.data.alertType === 'recovery') return 'ok-text';
            if (this.data.alertType === 'probe') return 'warn-text';
            if (this.data.alertType === 'keyword') return 'warn-text';

            const msg = this.data.msg || '';
            if (msg.indexOf('证书') !== -1) return 'warn-text';
            if (msg.indexOf('响应') !== -1 && msg.indexOf('超过') !== -1) return 'warn-text';
            if (this.data.alertType === 'ssl' || this.data.alertType === 'slow') return 'warn-text';

            if (this.data.alertType === 'timeout' || this.data.alertType === 'code' || this.data.alertType === 'err') {
                return 'danger-text';
            }
            // 兼容 alertType 为空的老数据
            if (msg.indexOf('状态码') !== -1 || msg.indexOf('请求失败') !== -1 || msg.indexOf('请求超时') !== -1) {
                return 'danger-text';
            }
            return '';
        },

        read: function () {
            const self = this;
            if (!this.data) return;
            new Utils().AjaxPost('/api/alert/read/' + this.data.alertId, {}, function (data) {
                UI.toast(data.msg || '');
                if (data.code === 0) {
                    self.data.read = 1;
                    if (self.onChange) self.onChange('read');
                }
            });
        },

        del: function () {
            const self = this;
            if (!this.data) return;
            UI.confirm('删除报警', '删除后不可恢复：' + (this.data.uri || this.data.host), function () {
                new Utils().AjaxPost('/api/alert/del/' + self.data.alertId, {}, function (data) {
                    UI.toast(data.msg || '');
                    if (data.code === 0) {
                        UI.closeDrawers();
                        if (self.onChange) self.onChange('del');
                    }
                });
            }, true);
        },

        gotoUri: function () {
            if (this.data && this.data.uri) window.open(this.data.uri, '_blank');
        }
    };
}

/* -------------------------------------------------------------------------- */

let Mail = Vue.reactive({
    init: { api: "/api/mail/init", data: false },
    param: {
        host: "smtp.qq.com",
        port: 25,
        from: "",
        authCode: "",
        toList: "",
        open: false,
    },
    infoApi: "/api/mail/info",
    setConfApi: "/api/mail/conf",
    sendApi: "/api/mail/sendTest",

    // 全局 Webhook：未单独配置 webhookUrl 的站点报警时调用
    // 支持自定义方法/请求头/请求体，适配企业微信、钉钉、飞书、Slack 等群机器人
    webhook: {
        url: "", open: false,
        method: "POST",
        contentType: "application/json",
        headerRows: [],
        body: "",
    },
    webhookInfoApi: "/api/webhook/info",
    webhookSetApi: "/api/webhook/conf",
    webhookTestApi: "/api/webhook/test",
    webhookPresetApi: "/api/webhook/preset",
    webhookPresets: [],
    webhookPresetKey: "default",
    webhookTestResult: null,
    webhookTesting: false,
    webhookSaving: false,

    // 邮件保存与「测试发送并保存」各自独立进行，用独立标志避免相互禁用
    saving: false,
    sending: false,

    toListJoin: function (toList) {
        return Array.isArray(toList) ? toList.join(";") : toList;
    },

    hasSet: function () {
        const self = this;
        new Utils().AjaxGet(this.init.api, function (data) {
            self.init.data = data.data;
        });
    },

    getInfo: function () {
        const self = this;
        new Utils().AjaxGet(this.infoApi, function (data) {
            if (data.code === 0 && data.data) {
                self.param = data.data;
            }
        });
        self.getWebhook();
    },

    getWebhook: function () {
        const self = this;
        new Utils().AjaxGet(this.webhookInfoApi, function (data) {
            if (data.code === 0 && data.data) {
                self.webhook = self.webhookFrom(data.data);
            }
        });
        if (this.webhookPresets.length === 0) {
            new Utils().AjaxGet(this.webhookPresetApi, function (data) {
                if (data.code === 0 && Array.isArray(data.data)) self.webhookPresets = data.data;
            });
        }
    },

    // webhookFrom / webhookPayload：后端配置（header map）与页面表单（headerRows）互转
    webhookFrom: function (cfg) {
        const c = cfg || {};
        const rows = [];
        if (c.header) {
            Object.keys(c.header).forEach(function (k) { rows.push({ k: k, v: c.header[k] }); });
        }
        return {
            url: c.url || "",
            open: c.open === true,
            method: c.method || "POST",
            contentType: c.contentType || "application/json",
            headerRows: rows,
            body: c.body || "",
        };
    },

    webhookPayload: function () {
        const w = this.webhook;
        const header = {};
        (w.headerRows || []).forEach(function (row) {
            const key = (row.k || "").trim();
            if (key) header[key] = row.v == null ? "" : String(row.v);
        });
        return {
            url: (w.url || "").trim(),
            open: w.open === true,
            method: w.method || "POST",
            contentType: (w.contentType || "").trim(),
            header: header,
            body: w.body || "",
        };
    },

    webhookAddRow: function () {
        if (!this.webhook.headerRows) this.webhook.headerRows = [];
        this.webhook.headerRows.push({ k: "", v: "" });
    },

    webhookRemoveRow: function (i) {
        const arr = this.webhook.headerRows;
        if (!arr) return;
        if (arr.length === 1) arr.splice(i, 1, { k: "", v: "" });
        else arr.splice(i, 1);
    },

    // 应用厂商模板：只替换方法/Content-Type/请求体，保留已填的 URL 与请求头
    applyWebhookPreset: function (key) {
        const preset = (this.webhookPresets || []).filter(function (p) { return p.key === key; })[0];
        if (!preset) return;
        this.webhookPresetKey = key;
        this.webhook.method = preset.method || "POST";
        this.webhook.contentType = preset.contentType || "";
        this.webhook.body = preset.body || "";
        this.webhookTestResult = null;
        if (preset.note) UI.toast(preset.note);
    },

    setWebhook: function () {
        const self = this;
        if (!(self.webhook.url || "").trim()) { UI.toast("请填写 Webhook URL"); return; }
        self.webhookSaving = true;
        new Utils().AjaxPost(this.webhookSetApi, this.webhookPayload(), function (data) {
            self.webhookSaving = false;
            UI.toast(data.msg || '');
            if (data.code === 0) self.getWebhook();
        }, function () {
            self.webhookSaving = false;
            UI.toast("保存失败");
        });
    },

    testWebhook: function () {
        const self = this;
        if (!(self.webhook.url || "").trim()) { UI.toast("请填写 Webhook URL"); return; }
        self.webhookTesting = true;
        self.webhookTestResult = null;
        new Utils().AjaxPost(this.webhookTestApi, this.webhookPayload(), function (data) {
            self.webhookTesting = false;
            // 失败时后端也会带 data（含接收端原始响应），方便直接看原因
            self.webhookTestResult = data.data || null;
            if (data.code === 0) {
                UI.toast(data.msg || "测试消息已发送");
                self.getWebhook();
            } else {
                UI.toast(data.msg || "测试失败");
            }
        }, function () {
            self.webhookTesting = false;
            UI.toast("测试失败：请求没有到达后端");
        });
    },

    setConf: function () {
        const self = this;
        if (self.saving) return;
        self.saving = true;
        this.param.toList = this.toListJoin(this.param.toList);
        this.param.port = Number(this.param.port);
        new Utils().AjaxPost(this.setConfApi, this.param, function (data) {
            self.saving = false;
            UI.toast(data.msg || '');
            if (data.code === 0) {
                // 只保存邮件，不再顺手关闭弹窗，避免用户以为 Webhook 也一起存了
                self.getInfo();
            }
        }, function () {
            self.saving = false;
            UI.toast('保存邮件配置失败，请稍后重试');
        });
    },

    send: function () {
        const self = this;
        if (self.sending) return;
        self.sending = true;
        this.param.toList = this.toListJoin(this.param.toList);
        this.param.port = Number(this.param.port);
        new Utils().AjaxPost(this.sendApi, this.param, function (data) {
            self.sending = false;
            UI.toast(data.msg || '');
            if (data.code === 0) self.getInfo();
        }, function () {
            self.sending = false;
            UI.toast('测试发送失败，请稍后重试');
        });
    },
});

/* -------------------------------------------------------------------------- */

/*
 * GlobalSet 全局设置：对所有站点生效的配置（目前是正文关键词）。
 * 独立于「邮件与通知」，从左侧栏「全局设置」进入。
 */
let GlobalSet = Vue.reactive({
    keyword: {
        confApi: "/api/keyword/conf",
        groups: [],          // 内置词库目录（含每个分组的完整词表）
        enabledGroups: [],   // 已启用的分组 id
        extraWordsText: "",  // 全局追加词（多行文本）
        defaultOnNewSite: true,
        expanded: {},        // 分组词表的展开状态
        saving: false,
        loaded: false,
    },

    // keywordGet 拉取全局配置与内置词库目录（只拉一次，弹窗复用）
    keywordGet: function (force) {
        const self = this;
        if (self.keyword.loaded && !force) return;
        new Utils().AjaxGet(self.keyword.confApi, function (data) {
            if (data.code !== 0 || !data.data) return;
            const conf = data.data.conf || {};
            self.keyword.groups = data.data.groups || [];
            self.keyword.enabledGroups = conf.enabledGroups || [];
            self.keyword.extraWordsText = (conf.extraWords || []).join("\n");
            self.keyword.defaultOnNewSite = conf.defaultOnNewSite !== false;
            self.keyword.loaded = true;
        });
    },

    // keywordToggleGroup 勾选/取消一个内置分组
    keywordToggleGroup: function (id) {
        const list = (this.keyword.enabledGroups || []).slice();
        const idx = list.indexOf(id);
        if (idx >= 0) list.splice(idx, 1);
        else list.push(id);
        this.keyword.enabledGroups = list;
    },

    // keywordToggleExpand 展开/收起某分组的完整词表
    keywordToggleExpand: function (id) {
        const next = {};
        Object.keys(this.keyword.expanded || {}).forEach(function (k) {
            next[k] = this.keyword.expanded[k];
        }, this);
        next[id] = !this.keyword.expanded[id];
        this.keyword.expanded = next;
    },

    // keywordBuiltinCount 已启用分组的词数合计
    keywordBuiltinCount: function () {
        const enabled = this.keyword.enabledGroups || [];
        let n = 0;
        (this.keyword.groups || []).forEach(function (g) {
            if (enabled.indexOf(g.id) >= 0) n += (g.words || []).length;
        });
        return n;
    },

    // keywordExtraCount 全局追加词数量
    keywordExtraCount: function () {
        return this.keywordExtraList().length;
    },

    keywordExtraList: function () {
        const out = [];
        String(this.keyword.extraWordsText || "").split(/[\n,，、]/).forEach(function (raw) {
            const w = raw.trim();
            if (w) out.push(w);
        });
        return out;
    },

    keywordEffectiveCount: function () {
        return this.keywordBuiltinCount() + this.keywordExtraCount();
    },

    // keywordBuiltinWordsFor 返回所有已启用内置分组的词（站点设置里展示「生效的内置词」）
    keywordBuiltinWordsFor: function () {
        const enabled = this.keyword.enabledGroups || [];
        const out = [];
        (this.keyword.groups || []).forEach(function (g) {
            if (enabled.indexOf(g.id) < 0) return;
            (g.words || []).forEach(function (w) { out.push(w); });
        });
        return out;
    },

    // keywordSave 保存全局关键词配置
    keywordSave: function () {
        const self = this;
        if (self.keyword.saving) return;
        self.keyword.saving = true;

        new Utils().AjaxPost(self.keyword.confApi, {
            enabledGroups: self.keyword.enabledGroups || [],
            extraWords: self.keywordExtraList(),
            defaultOnNewSite: !!self.keyword.defaultOnNewSite,
        }, function (data) {
            self.keyword.saving = false;
            UI.toast(data.msg || '');
            if (data.code === 0) self.keywordGet(true);
        }, function () {
            self.keyword.saving = false;
            UI.toast('保存失败，请稍后重试');
        });
    },
});

/* -------------------------------------------------------------------------- */

let AddWebSite = Vue.reactive({
    api: "/api/website/add",
    apiGet: "/api/website/list",
    param: {},
    list: [],
    listLoading: false,
    busy: false,
    next1Param: {
        hostProtocol: "https://",
        hostUrl: "",
        notes: "",
        monitorRate: 15,
        contrastUrl: "https://www.baidu.com",
        contrastTime: 1000,
        ping: "223.5.5.5",
        pingTime: 1000,
        webhookUrl: "",
    },
    next2Param: {
        uriDepth: 2,
        scanRate: 24,
        scanBadLink: true,
        scanTDK: false,
        scanExtLinks: false,
    },
    next3Param: {
        websiteSlowResponseTime: 3000,
        websiteSlowResponseCount: 3,
        SSLCertificateExpire: 14,
    },

    // 统一打开创建弹窗：先关掉可能还开着的详情抽屉/遮罩，
    // 并把上次请求异常残留的 busy 清掉，避免「点创建没反应」。
    openModal: function () {
        const self = AddWebSite;
        self.busy = false;
        UI.closeDrawers();

        const el = document.getElementById('addHostModal');
        if (!el) return;
        if (window.bootstrap && bootstrap.Modal) {
            bootstrap.Modal.getOrCreateInstance(el).show();
        } else {
            el.classList.add('show');
            el.style.display = 'block';
        }
    },

    addSubmit: function () {
        const self = AddWebSite;
        if (self.busy) return;

        const p1 = self.next1Param;
        const p2 = self.next2Param;
        const p3 = self.next3Param;

        // 用户经常直接粘贴完整 URL，先拆掉协议，避免拼成 https://https://...
        let raw = (p1.hostUrl || '').trim();
        if (!raw) { UI.toast('请输入站点地址'); return; }

        const scheme = raw.match(/^(https?):\/\//i);
        if (scheme) {
            p1.hostProtocol = scheme[1].toLowerCase() + '://';
            raw = raw.slice(scheme[0].length);
        }
        raw = raw.replace(/^\/+/, '');
        if (!raw || /\s/.test(raw)) { UI.toast('站点地址格式不正确'); return; }
        p1.hostUrl = raw;

        if (!p1.monitorRate || Number(p1.monitorRate) < 5) { UI.toast('监测频率不能小于 5 秒'); return; }
        if (Number(p3.websiteSlowResponseTime) < 100) { UI.toast('慢响应阈值不能小于 100ms'); return; }
        if (Number(p3.websiteSlowResponseCount) < 1) { UI.toast('连续次数不能小于 1'); return; }
        if (Number(p3.SSLCertificateExpire) < 1) { UI.toast('证书阈值不能小于 1 天'); return; }

        self.param = {
            host: p1.hostProtocol + raw,
            notes: p1.notes,
            monitorRate: Number(p1.monitorRate),
            contrastUrl: p1.contrastUrl,
            contrastTime: Number(p1.contrastTime),
            ping: p1.ping,
            pingTime: Number(p1.pingTime),
            webhookUrl: (p1.webhookUrl || '').trim(),
            uriDepth: Number(p2.uriDepth),
            scanRate: Number(p2.scanRate),
            scanBadLink: p2.scanBadLink,
            scanTDK: p2.scanTDK,
            scanExtLinks: p2.scanExtLinks,
            websiteSlowResponseTime: Number(p3.websiteSlowResponseTime),
            websiteSlowResponseCount: Number(p3.websiteSlowResponseCount),
            SSLCertificateExpire: Number(p3.SSLCertificateExpire),
        };

        self.busy = true;
        // 创建前 master 会先校验站点可访问性，可能需要几秒到几十秒，
        // 先给用户一个明确反馈，避免看起来「点了没反应」。
        UI.toast('正在校验站点可访问性，请稍候…');
        new Utils().AjaxPost(self.api, self.param, function (data) {
            self.busy = false;
            UI.toast(data.msg || '');
            if (data.code === 0) {
                const el = document.getElementById('addHostModal');
                if (el) bootstrap.Modal.getOrCreateInstance(el).hide();
                self.next1Param.hostUrl = '';
                self.next1Param.notes = '';
                setTimeout(function () { location.reload(); }, 500);
            }
        }, function () {
            self.busy = false;
            UI.toast('创建失败，请检查网络后重试');
        });
    },

    getList: function (cb) {
        const self = this;
        this.listLoading = true;
        new Utils().AjaxGet(this.apiGet, function (data) {
            self.listLoading = false;
            if (data.code === 0) {
                self.list = data.data || [];
                UI.setSiteCount(self.list.length);
            } else {
                UI.toast(data.msg || '');
            }
            if (cb) cb();
        }, function () {
            self.listLoading = false;
            UI.toast('站点列表加载失败');
            if (cb) cb();
        });
    }
});
