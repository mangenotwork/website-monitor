const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        return {
            maxTry: 3,
            summary: { total: 0, success: 0, failed: 0, pending: 0, mail: 0, webhook: 0 },
            list: [],
            total: 0,
            hasMore: false,
            page: 1,
            size: 30,
            channel: '',
            status: '',
            kw: '',
            loading: false,
            clearing: false,
            retrying: '',
            detail: null,
            reqSeq: 0,
            kwTimer: null,
        }
    },

    computed: {
        hasAny() { return this.summary.total > 0; },
    },

    created: function () {
        this.loadList();
        this.timer = window.setInterval(() => { this.loadList(); }, 45000);
    },

    unmounted: function () {
        window.clearInterval(this.timer);
        clearTimeout(this.kwTimer);
    },

    watch: {
        kw: function () {
            clearTimeout(this.kwTimer);
            this.kwTimer = setTimeout(() => this.loadList(), 300);
        },
    },

    methods: {
        shortHost: function (text) { return UI.shortHost(text); },

        createdAt: function (item) {
            const ts = Number(item ? item.createdAt || 0 : 0);
            return ts > 0 ? UI.fmtTime(ts) : '—';
        },

        // 模板里使用（模板作用域拿不到全局 UI，统一走组件方法）
        fmtTime: function (ts) {
            const n = Number(ts || 0);
            return n > 0 ? UI.fmtTime(n) : '—';
        },

        statusText: function (item) {
            if (!item) return '';
            if (item.status === 'success') return '成功';
            if (item.status === 'failed') return '失败';
            if (item.status === 'pending') return '待重试';
            return item.status || '—';
        },

        statusClass: function (item) {
            if (!item) return 'neutral';
            if (item.status === 'success') return 'ok';
            if (item.status === 'failed') return 'danger';
            if (item.status === 'pending') return 'warn';
            return 'neutral';
        },

        eventText: function (event) {
            if (event === 'alert') return '报警';
            if (event === 'recovery') return '恢复';
            if (event === 'test') return '测试';
            return event || '—';
        },

        setChannel: function (v) {
            this.channel = this.channel === v ? '' : v;
            this.loadList();
        },

        setStatus: function (v) {
            this.status = this.status === v ? '' : v;
            this.loadList();
        },

        loadList: function (reset) {
            if (reset !== false) this.page = 1;
            const seq = ++this.reqSeq;
            this.loading = true;

            const q = new URLSearchParams();
            q.set('page', String(this.page));
            q.set('size', String(this.size));
            if (this.channel) q.set('channel', this.channel);
            if (this.status) q.set('status', this.status);
            if (this.kw) q.set('kw', this.kw);

            common.AjaxGet('/api/notify/list?' + q.toString(), (data) => {
                if (seq !== this.reqSeq) return;
                this.loading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || '通知记录加载失败');
                    return;
                }
                const d = data.data || {};
                this.summary = d.summary || this.summary;
                this.total = d.total || 0;
                this.hasMore = !!d.hasMore;
                const rows = d.list || [];
                this.list = this.page === 1 ? rows : this.list.concat(rows);
            }, () => {
                if (seq !== this.reqSeq) return;
                this.loading = false;
                UI.toast('通知记录加载失败，请检查网络后重试');
            });
        },

        loadMore: function () {
            if (this.loading || !this.hasMore) return;
            this.page += 1;
            this.loadList(false);
        },

        openDetail: function (item) {
            if (!item || !item.id) return;
            common.AjaxGet('/api/notify/info/' + encodeURIComponent(item.id), (data) => {
                if (data.code !== 0) {
                    UI.toast(data.msg || '读取通知详情失败');
                    return;
                }
                this.detail = data.data;
                const el = document.getElementById('notifyDetailModal');
                if (el) bootstrap.Modal.getOrCreateInstance(el).show();
            });
        },

        retry: function (item) {
            if (!item || !item.id || item.status === 'success' || this.retrying) return;
            this.retrying = item.id;
            common.AjaxPost('/api/notify/retry/' + encodeURIComponent(item.id), {}, (data) => {
                this.retrying = '';
                UI.toast(data.msg || '');
                if (data.code === 0) {
                    setTimeout(() => { this.loadList(); }, 800);
                }
            }, () => {
                this.retrying = '';
                UI.toast('重试提交失败，请检查网络');
            });
        },

        clearFinished: function () {
            if (this.clearing) return;
            UI.confirm('清空已结束通知记录', '将删除全部已成功/已失败的通知记录，待重试记录会保留。', () => {
                this.clearing = true;
                common.AjaxPost('/api/notify/clear', {}, (data) => {
                    this.clearing = false;
                    UI.toast(data.msg || '');
                    if (data.code === 0) this.loadList();
                }, () => {
                    this.clearing = false;
                    UI.toast('清空失败，请稍后重试');
                });
            }, true);
        },
    },
});

app.mount('#app');
