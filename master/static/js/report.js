const { createApp } = Vue;
const common = new Utils;

/* ------------------------------------------------------------------ */
/* 日期工具：统一用 YYYY-MM-DD 字符串比较，避免时区/夏令时干扰          */
/* ------------------------------------------------------------------ */

function pad2(n) { return String(n).length < 2 ? '0' + n : String(n); }

function isoOf(d) {
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());
}

function todayISO(offset) {
    const d = new Date();
    d.setDate(d.getDate() + (offset || 0));
    return isoOf(d);
}

function isValidISO(s) {
    return /^\d{4}-\d{2}-\d{2}$/.test(String(s || ''));
}

function parseISO(s) {
    if (!isValidISO(s)) return null;
    const p = String(s).split('-');
    const d = new Date(Number(p[0]), Number(p[1]) - 1, Number(p[2]));
    if (isoOf(d) !== s) return null;
    return d;
}

function addDays(iso, n) {
    const d = parseISO(iso);
    if (!d) return iso;
    d.setDate(d.getDate() + n);
    return isoOf(d);
}

// 用 UTC 计算整天差，避免夏令时导致 23/25 小时
function diffDays(start, end) {
    const a = parseISO(start);
    const b = parseISO(end);
    if (!a || !b) return 0;
    const ua = Date.UTC(a.getFullYear(), a.getMonth(), a.getDate());
    const ub = Date.UTC(b.getFullYear(), b.getMonth(), b.getDate());
    return Math.round((ub - ua) / 86400000);
}

function alertTypeText(t) {
    switch (t) {
        case 'timeout': return '超时/慢响应';
        case 'code': return '状态码异常';
        case 'err': return '请求失败';
        case 'probe': return '探针异常';
        case 'ssl': return '证书异常';
        case 'keyword': return '正文关键词';
        case 'recovery': return '恢复正常';
        case '': return '其他';
        default: return t || '其他';
    }
}

function uriTypeText(t) {
    switch (t) {
        case 'Health': return '首页';
        case 'Random': return '随机页面';
        case 'Point': return '监测点';
        case 'SSL': return '证书';
        case 'Probe': return '探针';
        case '': return '—';
        default: return t;
    }
}

const app = createApp({
    data() {
        const params = new URLSearchParams(location.search);
        const startParam = isValidISO(params.get('start')) ? params.get('start') : '';
        const endParam = isValidISO(params.get('end')) ? params.get('end') : '';
        const today = todayISO(0);

        let start = addDays(today, -6);
        let end = today;
        if (startParam && endParam) {
            start = startParam;
            end = endParam;
            if (start > end) { const tmp = start; start = end; end = tmp; }
        } else if (startParam) {
            start = startParam;
            end = startParam;
        } else if (endParam) {
            start = endParam;
            end = endParam;
        }

        let date = isValidISO(params.get('date')) ? params.get('date') : '';
        if (!date || date < start || date > end) date = end;

        return {
            sites: [],
            host: params.get('host') || '',
            start: start,
            end: end,
            date: date,
            preset: (startParam || endParam) ? 'custom' : '7d',
            maxDays: 31,
            summary: null,
            dayReport: null,
            days: [],
            summaryLoading: false,
            dayLoading: false,
            loadError: '',
            summarySeq: 0,
            daySeq: 0,
        }
    },

    computed: {
        kpi() {
            const s = (this.summary && this.summary.summary) || {};
            return {
                sites: s.sites || 0,
                sitesWithData: s.sitesWithData || 0,
                probes: s.probes || 0,
                total: s.total || 0,
                up: s.up || 0,
                availability: Number(s.availability) || 0,
                avgMs: s.avgMs || 0,
                p95Ms: s.p95Ms || 0,
                maxMs: s.maxMs || 0,
                alerts: s.alerts || 0,
                alertSites: s.alertSites || 0,
                certWarn: s.certWarn || 0,
                daysCount: this.summary ? (this.summary.daysCount || this.days.length) : 0,
            };
        },
        daysDesc() { return this.days.slice().reverse(); },
        daySites() { return (this.dayReport && this.dayReport.sites) || []; },
        dayAlerts() { return (this.dayReport && this.dayReport.alerts) || []; },
        alertsDesc() { return this.dayAlerts.slice().reverse(); },
        dayPanelText() {
            const s = (this.dayReport && this.dayReport.summary) || {};
            return '样本 ' + (s.total || 0) + ' · 报警 ' + (s.alerts || 0) + ' 条';
        },
    },

    created: function () {
        const self = this;
        this.loadSites(function () { self.loadSummary(true); });
    },

    methods: {
        shortHost: function (text) { return UI.shortHost(text); },

        weekday: function (iso) {
            const d = parseISO(iso);
            if (!d) return '';
            return ['周日', '周一', '周二', '周三', '周四', '周五', '周六'][d.getDay()];
        },

        hm: function (time) {
            const s = String(time || '');
            return s.length >= 16 ? s.slice(11, 16) : s;
        },

        loadSites: function (cb) {
            const self = this;
            common.AjaxGet('/api/website/list', function (data) {
                if (data.code === 0) {
                    self.sites = data.data || [];
                    if (self.host) {
                        let exists = false;
                        for (let i = 0; i < self.sites.length; i++) {
                            if (self.sites[i].hostID === self.host) { exists = true; break; }
                        }
                        if (!exists) self.host = '';
                    }
                }
                if (cb) cb();
            }, function () {
                if (cb) cb();
            });
        },

        // 校验日期范围：结束不早于开始，跨度不超过后端上限
        validateRange: function () {
            if (!parseISO(this.start)) { this.start = addDays(todayISO(0), -6); }
            if (!parseISO(this.end)) { this.end = todayISO(0); }
            if (this.start > this.end) this.end = this.start;

            const days = diffDays(this.start, this.end) + 1;
            if (days > this.maxDays) {
                this.start = addDays(this.end, -(this.maxDays - 1));
                UI.toast('查询范围最多 ' + this.maxDays + ' 天，开始日期已自动调整');
            }
            return true;
        },

        dateInRange: function (iso) {
            return !!iso && iso >= this.start && iso <= this.end;
        },

        // 优先选结束日；结束日没有数据时回退到区间内最近一个有数据的日期
        pickDate: function (rows, fallback) {
            let best = '';
            for (let i = 0; i < rows.length; i++) {
                if (rows[i].total > 0) best = rows[i].date;
            }
            return best || fallback;
        },

        loadSummary: function (autoPick) {
            const self = this;
            if (!self.validateRange()) return;

            const seq = ++self.summarySeq;
            self.summaryLoading = true;
            self.loadError = '';

            let url = '/api/report/summary?start=' + encodeURIComponent(self.start) +
                '&end=' + encodeURIComponent(self.end);
            if (self.host) url += '&host=' + encodeURIComponent(self.host);

            common.AjaxGet(url, function (data) {
                if (seq !== self.summarySeq) return;
                self.summaryLoading = false;

                if (data.code !== 0) {
                    self.loadError = data.msg || '加载报表失败';
                    UI.toast(self.loadError);
                    return;
                }

                self.summary = data.data;
                self.days = (data.data && data.data.days) || [];
                self.maxDays = (data.data && data.data.maxDays) || 31;

                if (autoPick || !self.dateInRange(self.date)) {
                    self.date = self.pickDate(self.days, self.end);
                }

                self.syncUrl();
                self.loadDay();
            }, function () {
                if (seq !== self.summarySeq) return;
                self.summaryLoading = false;
                self.loadError = '报表加载失败，请检查网络后重试';
                UI.toast(self.loadError);
            });
        },

        loadDay: function () {
            const self = this;
            if (!self.dateInRange(self.date)) {
                self.date = self.end;
            }

            const seq = ++self.daySeq;
            self.dayLoading = true;

            let url = '/api/report/day?date=' + encodeURIComponent(self.date);
            if (self.host) url += '&host=' + encodeURIComponent(self.host);

            common.AjaxGet(url, function (data) {
                if (seq !== self.daySeq) return;
                self.dayLoading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || '加载当天明细失败');
                    self.dayReport = null;
                    return;
                }
                self.dayReport = data.data;
                self.syncUrl();
            }, function () {
                if (seq !== self.daySeq) return;
                self.dayLoading = false;
                UI.toast('加载当天明细失败，请稍后重试');
            });
        },

        selectDay: function (iso) {
            if (!iso) return;
            this.date = iso;
            this.loadDay();
        },

        setPreset: function (name) {
            const today = todayISO(0);
            if (name === 'custom') {
                this.preset = 'custom';
                return;
            }

            if (name === 'today') {
                this.start = today;
                this.end = today;
                this.date = today;
            } else if (name === 'yesterday') {
                const y = addDays(today, -1);
                this.start = y;
                this.end = y;
                this.date = y;
            } else if (name === '7d') {
                this.end = today;
                this.start = addDays(today, -6);
                this.date = today;
            } else if (name === '30d') {
                this.end = today;
                this.start = addDays(today, -29);
                this.date = today;
            }
            this.preset = name;
            // 近 7/30 天是“看区间”，日期默认选最近有数据的一天；今天/昨天是明确指定日期
            this.loadSummary(name === '7d' || name === '30d');
        },

        onStartChange: function () {
            this.preset = 'custom';
            this.loadSummary(true);
        },

        onEndChange: function () {
            this.preset = 'custom';
            this.loadSummary(true);
        },

        onHostChange: function () {
            this.loadSummary(true);
        },

        refresh: function () {
            const self = this;
            this.loadSites(function () { self.loadSummary(true); });
            UI.toast('正在刷新巡检报表…');
        },

        syncUrl: function () {
            try {
                const u = new URL(location.href);
                u.searchParams.set('start', this.start);
                u.searchParams.set('end', this.end);
                u.searchParams.set('date', this.date);
                if (this.host) u.searchParams.set('host', this.host);
                else u.searchParams.delete('host');
                history.replaceState(null, '', u);
            } catch (e) { }
        },

        exportReport: function (format) {
            if (!this.summary) {
                UI.toast('报表还在加载，请稍候');
                return;
            }
            let url = '/api/report/export?format=' + encodeURIComponent(format) +
                '&start=' + encodeURIComponent(this.start) +
                '&end=' + encodeURIComponent(this.end);
            if (this.host) url += '&host=' + encodeURIComponent(this.host);

            UI.toast(format === 'csv' ? '正在生成 CSV 报表…' : '正在生成 Excel 报表…');
            window.location.href = url;
        },

        /* ------------------------ 展示辅助 ------------------------ */

        barWidth: function (row) {
            const v = Number(row.availability) || 0;
            return Math.max(1.5, Math.min(100, v)) + '%';
        },

        availClass: function (row) {
            const v = Number(row.availability) || 0;
            if (v >= 99.5) return 'ok';
            if (v >= 95) return 'warn';
            return 'danger';
        },

        availTextClass: function (row) {
            const v = Number(row.availability) || 0;
            if (v >= 99.5) return '';
            if (v >= 95) return 'warn-text';
            return 'danger-text';
        },

        siteStatusText: function (site) {
            if (!site.total) return '无数据';
            if (site.alerts > 0) return '异常';
            const v = Number(site.availability) || 0;
            if (v < 99.9) return '波动';
            return '正常';
        },

        siteStatusClass: function (site) {
            if (!site.total) return 'off';
            if (site.alerts > 0) return 'danger';
            const v = Number(site.availability) || 0;
            if (v < 99.9) return 'wait';
            return 'ok';
        },

        certText: function (site) {
            if (!site.certDays) return '—';
            return site.certDays + ' 天';
        },

        certClass: function (site) {
            if (!site.certDays) return 'muted';
            if (site.certLimit && site.certDays <= site.certLimit) return 'warn-text';
            return '';
        },

        probeTitle: function (site) {
            if (!site.probes || site.probes.length === 0) return '—';
            return site.probes.join('、');
        },

        alertTagClass: function (alert) {
            const t = alert.alertType;
            if (t === 'code' || t === 'err') return 'danger';
            if (t === 'recovery') return 'ok';
            if (t === 'probe') return 'neutral';
            return 'warn';
        },

        alertTypeText: alertTypeText,
        uriTypeText: uriTypeText,
    },
});
app.mount('#app');
