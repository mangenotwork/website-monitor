const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        const params = new URLSearchParams(location.search);
        return {
            summary: {
                total: 0, https: 0, ok: 0, warn: 0, expired: 0, unchecked: 0, noHTTPS: 0,
            },
            list: [],
            loading: false,
            filter: 'all',
            kw: '',
            hostFilter: params.get('host') || '',
            checkingId: '',
            batchTask: '',
            batchRunning: false,
            batchDone: 0,
            batchTotal: 0,
            batchStatusText: '',
            batchTimer: null,
        }
    },

    computed: {
        filtered() {
            const filter = this.filter;
            const kw = (this.kw || '').toLowerCase();
            const hostFilter = this.hostFilter;
            return this.list.filter(function (item) {
                if (hostFilter && item.hostID !== hostFilter) return false;
                if (filter !== 'all' && item.status !== filter) return false;
                if (kw) {
                    const text = ((item.host || '') + ' ' + (item.notes || '') + ' ' + (item.issuer || '')).toLowerCase();
                    if (text.indexOf(kw) === -1) return false;
                }
                return true;
            });
        },
        hostFilterLabel() {
            if (!this.hostFilter) return '';
            for (let i = 0; i < this.list.length; i++) {
                if (this.list[i].hostID === this.hostFilter) return UI.shortHost(this.list[i].host);
            }
            return this.hostFilter;
        },
        batchPercent() {
            return this.batchPercentValue();
        },
    },

    created: function () {
        this.loadList();
    },

    unmounted: function () {
        clearTimeout(this.batchTimer);
    },

    methods: {
        shortHost: function (text) { return UI.shortHost(text); },

        loadList: function () {
            const self = this;
            self.loading = true;
            common.AjaxGet('/api/cert/list', function (data) {
                self.loading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || '证书列表加载失败');
                    return;
                }
                const d = data.data || {};
                self.summary = d.summary || self.summary;
                self.list = d.list || [];
            }, function () {
                self.loading = false;
                UI.toast('证书列表加载失败，请稍后重试');
            });
        },

        setFilter: function (filter) {
            this.filter = filter;
        },

        clearHostFilter: function () {
            this.hostFilter = '';
            try {
                const u = new URL(location.href);
                u.searchParams.delete('host');
                history.replaceState(null, '', u);
            } catch (e) { }
        },

        statusText: function (item) {
            switch (item.status) {
                case 'ok': return '正常';
                case 'warn': return '临期';
                case 'expired': return '已过期';
                case 'unchecked': return '未检测';
                case 'nohttps': return '无 HTTPS';
                default: return item.status || '—';
            }
        },

        statusClass: function (item) {
            switch (item.status) {
                case 'ok': return 'ok';
                case 'warn': return 'warn';
                case 'expired': return 'danger';
                case 'nohttps': return 'neutral';
                default: return 'neutral';
            }
        },

        daysText: function (item) {
            if (!item.https) return '—';
            if (item.status === 'unchecked') return '—';
            if (item.days < 0) return '已过期 ' + Math.abs(item.days) + ' 天';
            return item.days + ' 天';
        },

        expireText: function (ts) {
            if (!ts) return '—';
            return UI.fmtTime(ts).slice(0, 10);
        },

        checkedText: function (item) {
            if (!item.checkedAt) return '—';
            return UI.fmtTime(item.checkedAt).slice(5, 16);
        },

        sourceText: function (item) {
            if (item.source === 'probe') return '探针上报';
            if (item.source === 'collect') return '站点采集';
            return '未检测';
        },

        batchPercentValue: function () {
            if (!this.batchTotal || this.batchTotal <= 0) return 0;
            return Math.max(0, Math.min(100, this.batchDone / this.batchTotal * 100));
        },

        checkOne: function (item) {
            const self = this;
            if (!item || !item.https || self.checkingId) return;

            self.checkingId = item.hostID;
            common.AjaxPost('/api/cert/check/' + item.hostID, {}, function (data) {
                self.checkingId = '';
                UI.toast(data.msg || (data.code === 0 ? '检测完成' : '检测失败'));
                if (data.code === 0) self.loadList();
            }, function () {
                self.checkingId = '';
                UI.toast('证书检测失败，请检查网络后重试');
            });
        },

        checkAll: function () {
            const self = this;
            if (self.batchRunning || self.summary.https === 0) return;

            self.batchRunning = true;
            self.batchTask = '';
            self.batchDone = 0;
            self.batchTotal = self.summary.https;
            self.batchStatusText = '正在启动…';

            common.AjaxPost('/api/cert/checkAll', {}, function (data) {
                if (data.code !== 0) {
                    self.batchRunning = false;
                    UI.toast(data.msg || '批量检测启动失败');
                    return;
                }
                const d = data.data || {};
                self.batchTask = d.taskId || '';
                self.batchTotal = d.total || self.batchTotal;
                self.batchStatusText = '检测中，页面会自动刷新';
                self.pollBatch();
            }, function () {
                self.batchRunning = false;
                UI.toast('批量检测启动失败，请稍后重试');
            });
        },

        pollBatch: function () {
            const self = this;
            clearTimeout(self.batchTimer);
            if (!self.batchTask) return;

            self.batchTimer = setTimeout(function () {
                common.AjaxGet('/api/cert/task/' + encodeURIComponent(self.batchTask), function (data) {
                    if (data.code !== 0) {
                        self.batchRunning = false;
                        self.batchStatusText = '任务查询失败';
                        UI.toast(data.msg || '批量检测任务查询失败');
                        return;
                    }

                    const task = data.data || {};
                    self.batchDone = task.done || 0;
                    self.batchTotal = task.total || self.batchTotal;
                    if (task.status === 'pending') {
                        self.batchRunning = true;
                        self.batchStatusText = '检测中，页面会自动刷新';
                        self.pollBatch();
                        return;
                    }

                    self.batchRunning = false;
                    self.batchStatusText = task.status === 'error' ? (task.error || '批量检测失败') : '检测完成，已刷新列表';
                    if (task.status === 'error' && task.error) UI.toast(task.error);
                    else UI.toast('批量证书检测完成');
                    self.loadList();
                }, function () {
                    self.batchRunning = false;
                    self.batchStatusText = '任务查询失败';
                    UI.toast('批量检测任务查询失败');
                });
            }, 1000);
        },

        stopBatchView: function () {
            clearTimeout(this.batchTimer);
            this.batchTask = '';
            this.batchStatusText = '';
        },
    },
});

app.mount('#app');
