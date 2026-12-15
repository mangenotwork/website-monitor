const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        const params = new URLSearchParams(location.search);
        const segParam = params.get("seg");
        const segs = ["all", "unread", "timeout", "code"];
        return {
            mail: Mail,
            globalSet: GlobalSet,
            alertDetail: newAlertDetail(),
            alerts: {
                api: "/api/alert/list",
                read: function (id) { return "/api/alert/read/" + id; },
                del: function (id) { return "/api/alert/del/" + id; },
                list: [],
                total: 0,
                unread: 0,
                counts: { all: 0, unread: 0, timeout: 0, code: 0, keyword: 0 },
                hosts: [],
                page: 1,
                size: 100,
                hasMore: true,
                loading: false,
            },
            marking: false,
            selected: [],
            batchBusy: false,
            seg: segs.indexOf(segParam) !== -1 ? segParam : "all",
            kw: "",
            hostFilter: params.get("host") || "",
            reqSeq: 0,
            kwTimer: null,
        }
    },

    computed: {
        unread() { return this.alerts.unread; },
        hostCount() { return this.alerts.hosts.length; },
        hosts() { return this.alerts.hosts; },
        // 当前筛选站点的可读域名（下拉为 hostId，提示条要显示域名）
        hostFilterHost() {
            const id = this.hostFilter;
            if (!id) return "";
            const hit = this.alerts.hosts.filter(function (h) { return h.id === id; })[0];
            return hit ? hit.host : "";
        },
        counts() { return this.alerts.counts; },
        // 服务端已经完成筛选与排序，这里只做别名，模板无需改动
        filtered() { return this.alerts.list; },
        selectedCount() { return this.selected.length; },
        allSelected() {
            if (this.filtered.length === 0) return false;
            const self = this;
            return this.filtered.every(function (i) { return self.selected.indexOf(i.alertId) !== -1; });
        },
    },

    watch: {
        kw: function () {
            const self = this;
            clearTimeout(this.kwTimer);
            this.kwTimer = setTimeout(function () { self.getList(true); }, 300);
        },
    },

    created: function () {
        this.mail.getInfo();
        this.getList(true);
    },

    methods: {
        // reset=true 重新从第 1 页加载；false 追加下一页（下拉到底触发）
        getList: function (reset) {
            const t = this;

            if (reset) {
                t.reqSeq++;              // 让在途的旧请求失效
                t.alerts.page = 1;
                t.alerts.hasMore = true;
                t.alerts.loading = false;
                t.selected = [];          // 重新加载/切换筛选后清空选择

                const wrap = t.$refs.scrollWrap;
                if (wrap) wrap.scrollTop = 0;
            } else if (t.alerts.loading || !t.alerts.hasMore) {
                return;
            }

            t.alerts.loading = true;
            const seq = ++t.reqSeq;

            const q = new URLSearchParams();
            q.set("page", String(t.alerts.page));
            q.set("size", String(t.alerts.size));
            if (t.seg !== "all") q.set("seg", t.seg);
            if (t.hostFilter) q.set("host", t.hostFilter);
            if (t.kw) q.set("kw", t.kw);

            common.AjaxGet(t.alerts.api + "?" + q.toString(), function (data) {
                if (seq !== t.reqSeq) return;
                t.alerts.loading = false;
                if (data.code !== 0) { UI.toast(data.msg || ""); return; }

                const d = data.data || {};
                const list = d.list || [];
                t.alerts.list = reset ? list : t.alerts.list.concat(list);
                t.alerts.total = d.count || 0;
                t.alerts.unread = d.unread || 0;
                t.alerts.counts = d.counts || { all: 0, unread: 0, timeout: 0, code: 0, keyword: 0 };
                t.alerts.hosts = d.hosts || [];
                t.alerts.hasMore = !!d.hasMore;
                if (t.alerts.hasMore) t.alerts.page += 1;
                UI.setAlertBadge(t.alerts.unread);
            }, function () {
                if (seq !== t.reqSeq) return;
                t.alerts.loading = false;
                UI.toast("报警加载失败，请稍后重试");
            });
        },

        loadMore: function () {
            this.getList(false);
        },

        onScroll: function (e) {
            const el = e.target;
            if (!el || this.alerts.loading || !this.alerts.hasMore) return;
            if (el.scrollTop + el.clientHeight >= el.scrollHeight - 80) {
                this.getList(false);
            }
        },

        reload: function () {
            this.getList(true);
        },

        open: function (item) {
            const self = this;
            const wasUnread = item.read === 0;
            this.alertDetail.open(item, function (reason) {
                if (reason === 'del' || self.seg === 'unread') {
                    self.getList(true);
                    return;
                }
                // 其余筛选下就地更新，避免标记已读后跳回第一页
                if (reason === 'read' && wasUnread) {
                    self.alerts.unread = Math.max(0, self.alerts.unread - 1);
                    self.alerts.counts.unread = self.alerts.unread;
                    UI.setAlertBadge(self.alerts.unread);
                }
            });
        },

        isSelected: function (id) {
            return this.selected.indexOf(id) !== -1;
        },

        toggle: function (id) {
            const i = this.selected.indexOf(id);
            if (i === -1) this.selected.push(id);
            else this.selected.splice(i, 1);
        },

        toggleAll: function (e) {
            if (e.target.checked) {
                this.selected = this.filtered.map(function (i) { return i.alertId; });
            } else {
                this.selected = [];
            }
        },

        clearSel: function () {
            this.selected = [];
        },

        batchRead: function () {
            if (this.batchBusy || this.selected.length === 0) return;

            const self = this;
            this.batchBusy = true;
            common.AjaxPost("/api/alert/batch/read", { ids: this.selected }, function (data) {
                self.batchBusy = false;
                UI.toast(data.msg || "");
                if (data.code === 0) {
                    self.selected = [];
                    self.getList(true);
                }
            }, function () {
                self.batchBusy = false;
                UI.toast("操作失败，请检查网络后重试");
            });
        },

        batchDelete: function () {
            if (this.batchBusy || this.selected.length === 0) return;

            const self = this;
            const count = this.selected.length;
            UI.confirm("删除报警", "将删除选中的 " + count + " 条报警，删除后不可恢复。", function () {
                self.batchBusy = true;
                common.AjaxPost("/api/alert/batch/del", { ids: self.selected }, function (data) {
                    self.batchBusy = false;
                    UI.toast(data.msg || "");
                    if (data.code === 0) {
                        self.selected = [];
                        self.getList(true);
                    }
                }, function () {
                    self.batchBusy = false;
                    UI.toast("操作失败，请检查网络后重试");
                });
            }, true);
        },

        setSeg: function (seg) {
            if (this.seg === seg) return;
            this.seg = seg;
            this.syncUrl();
            this.getList(true);
        },

        onHostChange: function () {
            this.syncUrl();
            this.getList(true);
        },

        // clearHostFilter 清除站点筛选，回到全部站点
        clearHostFilter: function () {
            this.hostFilter = "";
            this.onHostChange();
        },

        syncUrl: function () {
            const u = new URL(location.href);
            if (this.seg === "all") u.searchParams.delete("seg");
            else u.searchParams.set("seg", this.seg);
            if (this.hostFilter) u.searchParams.set("host", this.hostFilter);
            else u.searchParams.delete("host");
            try { history.replaceState(null, "", u); } catch (e) { }
        },

        typeClass: function (item) {
            const t = this.typeText(item);
            if (t === "恢复") return "ok";
            if (t === "证书" || t === "慢响应" || t === "探针") return "warn";
            return "danger";
        },

        typeText: function (item) {
            const msg = item.msg || "";
            if (item.alertType === "recovery") return "恢复";
            if (item.alertType === "probe") return "探针";
            if (msg.indexOf("证书") !== -1) return "证书";
            if (msg.indexOf("响应") !== -1 && msg.indexOf("超过") !== -1) return "慢响应";
            const map = { timeout: "超时", code: "状态码", err: "请求失败" };
            return map[item.alertType] || "异常";
        },

        timeText: function (item) {
            if (!item) return "—";
            const ts = Number(item.timeUnix || 0);
            if (ts > 0) return UI.fmtTime(ts).slice(5, 16); // 浏览器本地时区
            const s = String(item.date || "");
            return s.length >= 19 ? s.slice(5, 19) : s;
        },

        shortHost: function (text) {
            return UI.shortHost(text);
        },

        markAllRead: function () {
            const self = this;
            if (this.marking) return;
            if (this.alerts.unread === 0) { UI.toast("没有未读报警"); return; }

            UI.confirm("全部标记为已读", "将把全部站点的 " + this.alerts.unread + " 条未读报警标记为已读（不受当前筛选影响）。", function () {
                self.marking = true;
                common.AjaxPost("/api/alert/all/read", {}, function (data) {
                    self.marking = false;
                    UI.toast(data.msg || "已全部标记为已读");
                    self.getList(true);
                }, function () {
                    self.marking = false;
                    UI.toast("操作失败，请检查网络后重试");
                });
            });
        },
    },
});
app.mount('#app');
