const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            monitor: {
                api: "/api/monitor/list?detail=1",
                list: [],
            },
            loading: false,
            syncingProbe: "",
            syncingAll: false,
        }
    },

    computed: {
        online() { return this.monitor.list.filter(function (i) { return i.online === true; }).length; },
        total() { return this.monitor.list.length; },
        synced() {
            return this.monitor.list.filter(function (i) {
                return i.reconcile && i.reconcile.status === 'synced' && !i.reconcile.stale;
            }).length;
        },
        drift() {
            return this.monitor.list.filter(function (i) {
                if (!i.reconcile) return i.online === true;
                const st = i.reconcile.status;
                return st === 'drift' || st === 'error' || i.reconcile.stale ||
                    (st === 'unknown' && i.online === true);
            }).length;
        },
    },

    created: function () {
        const t = this;
        t.mail.getInfo();
        t.getList();
        t.timer = window.setInterval(function () { t.getList(); }, 60000);
    },

    destroyed: function () {
        window.clearInterval(this.timer);
    },

    methods: {
        getList: function (cb) {
            const t = this;
            t.loading = true;
            common.AjaxGet(t.monitor.api, function (data) {
                t.loading = false;
                if (data.code === 0) {
                    t.monitor.list = data.data || [];
                    UI.setProbeStatus(t.online, t.total);
                }
                if (cb) cb();
            }, function () {
                t.loading = false;
                UI.toast("探针状态加载失败");
                if (cb) cb();
            });
        },

        refresh: function () {
            if (this.loading) return;
            const t = this;
            t.getList(function () { UI.toast("已刷新探针状态"); });
        },

        installConf: function () {
            const host = location.hostname || "127.0.0.1";
            const http = location.origin || ("http://" + host + ":18888");
            return "master: " + host + ":18889\n" +
                "masterHTTP: " + http + "\n" +
                "clientName: node2\n" +
                "connCode: qwert\n" +
                "connSecret: abc123!@";
        },

        hostName: function (item) {
            if (item.osInfo && item.osInfo.hostName) return item.osInfo.hostName;
            return item.name || item.key || "—";
        },

        osLine: function (item) {
            if (!item.osInfo) return "—";
            const o = item.osInfo;
            const parts = [];
            if (o.osType || o.osArch) {
                const os = o.osType ? (o.osType.charAt(0).toUpperCase() + o.osType.slice(1)) : "";
                parts.push((os + " " + (o.osArch || "")).trim());
            }
            if (o.cpuCoreNumber) parts.push(o.cpuCoreNumber);
            return parts.join(" · ") || "—";
        },

        addrLine: function (item) {
            if (item.publicIP && item.publicIPAddr) return item.publicIPAddr;
            return item.addr || "—";
        },

        lastSeen: function (item) {
            return UI.ago(item.lastTime);
        },

        syncStatusText: function (item) {
            const st = item.reconcile;
            if (!st || st.status === 'unknown') return item.online ? '未上报' : '未上报';
            if (st.stale && st.status === 'synced') return '上报过期';
            if (st.status === 'synced') return '一致';
            if (st.status === 'error') return '拉取失败';
            if (st.status === 'drift') return '待同步';
            return '未上报';
        },

        syncTagClass: function (item) {
            const st = item.reconcile;
            if (!st || st.status === 'unknown') return 'neutral';
            if (st.status === 'error') return 'danger';
            if (st.status === 'drift' || st.stale) return 'warn';
            return 'ok';
        },

        syncCount: function (item) {
            const st = item.reconcile;
            if (!st || st.status === 'unknown') return '';
            if (st.status === 'synced' && !st.stale) return '已加载 ' + st.reported;
            return '已加载 ' + st.reported + ' / ' + st.expected;
        },

        syncDetail: function (item) {
            const st = item.reconcile;
            if (!st || st.status === 'unknown') {
                if (!item.online) return '探针离线';
                return '等待探针上报配置（旧版本探针或刚上线）';
            }
            if (st.error) return st.error;
            if (st.stale) return '上次上报 ' + UI.ago(st.lastReportAt) + '，请检查探针或 HTTP 连通性';
            if (st.status === 'drift' || st.status === 'error') {
                const parts = [];
                if (st.missing && st.missing.length) parts.push('缺失 ' + st.missing.length);
                if (st.extra && st.extra.length) parts.push('多出 ' + st.extra.length);
                if (st.versionMismatch && st.versionMismatch.length) parts.push('变更 ' + st.versionMismatch.length);
                if (parts.length) return parts.join(' · ');
            }
            return '配置一致 · ' + UI.ago(st.lastReportAt) + ' 上报';
        },

        syncTip: function (item) {
            const st = item.reconcile;
            if (!st) return '';
            const lines = [];
            if (st.probeVersion) lines.push('探针版本: ' + st.probeVersion);
            if (st.lastReportAt) lines.push('最近上报: ' + UI.fmtTime(st.lastReportAt));
            if (st.missing && st.missing.length) lines.push('master 有、探针缺失: ' + st.missing.join(', '));
            if (st.extra && st.extra.length) lines.push('探针多出（master 已删除）: ' + st.extra.join(', '));
            if (st.versionMismatch && st.versionMismatch.length) lines.push('配置版本不一致: ' + st.versionMismatch.join(', '));
            if (st.error) lines.push('探针错误: ' + st.error);
            return lines.join('\n');
        },

        reconcile: function (item) {
            const t = this;
            if (!item || !item.name || t.syncingProbe) return;
            t.syncingProbe = item.name;
            common.AjaxPost('/api/monitor/reconcile/' + encodeURIComponent(item.name), {}, function (data) {
                t.syncingProbe = "";
                UI.toast(data.msg || '已发送对账通知');
                setTimeout(function () { t.getList(); }, 1200);
            }, function () {
                t.syncingProbe = "";
                UI.toast('对账通知发送失败');
            });
        },

        reconcileAll: function () {
            const t = this;
            if (t.syncingAll) return;
            t.syncingAll = true;
            common.AjaxPost('/api/monitor/reconcileAll', {}, function (data) {
                t.syncingAll = false;
                UI.toast(data.msg || '已下发对账通知');
                setTimeout(function () { t.getList(); }, 1200);
            }, function () {
                t.syncingAll = false;
                UI.toast('对账通知发送失败');
            });
        },

        copy: function (text) {
            UI.copy(text);
        },
    },
});
app.mount('#app');
