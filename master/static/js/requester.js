const { createApp } = Vue;
const common = new Utils;

function reqRows(map) {
    const rows = [];
    if (map) {
        Object.keys(map).forEach(function (k) { rows.push({ k: k, v: map[k] }); });
    }
    if (rows.length === 0) rows.push({ k: "", v: "" });
    return rows;
}

function reqMap(rows) {
    const out = {};
    (rows || []).forEach(function (row) {
        const key = (row.k || "").trim();
        if (key) out[key] = row.v == null ? "" : String(row.v);
    });
    return out;
}

function reqMethods() {
    return ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"];
}

function reqBodyTypes() {
    return [
        { value: "none", label: "无" },
        { value: "json", label: "JSON" },
        { value: "form-data", label: "form-data" },
        { value: "x-www-form-urlencoded", label: "表单" },
        { value: "xml", label: "XML" },
        { value: "text", label: "Text" },
    ];
}

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            methods: reqMethods(),
            bodyTypes: reqBodyTypes(),

            param: {
                tabId: "",
                savedId: "",
                monitor: "",
                name: "新建请求",
                note: "",
                method: "GET",
                url: "",
                userAgent: "",
                timeoutMs: 15000,
                insecureTLS: false,
                headerRows: [{ k: "", v: "" }],
                queryRows: [{ k: "", v: "" }],
                bodyType: "none",
                bodyJson: "",
                bodyText: "",
                bodyXml: "",
                bodyFormRows: [{ k: "", v: "" }],
                bodyXWWRows: [{ k: "", v: "" }],
            },
            resp: {},
            sending: false,
            editTab: "header",
            respTab: "body",
            remoteTask: null,
            pollTimer: null,

            nowReqList: { api: "/api/requester/list", list: [] },
            monitors: [],
            history: { list: [], loading: false },
            historyKw: "",
            saved: { list: [], loading: false },
            savedKw: "",
            sideTab: "history",

            saveForm: { id: "", name: "", folder: "", note: "" },
            savingRequest: false,
            saveModal: null,

            recordDetail: {},
            recordTab: "body",
            recordModal: null,
        };
    },

    created: function () {
        const t = this;
        t.mail.getInfo();
        t.loadMonitors();
        t.loadHistory();
        t.loadSaved();
        t.getNowReqList();
    },

    mounted: function () {
        const saveEl = document.getElementById("requesterSaveModal");
        if (saveEl && window.bootstrap) this.saveModal = new bootstrap.Modal(saveEl);
        const recordEl = document.getElementById("requesterRecordModal");
        if (recordEl && window.bootstrap) this.recordModal = new bootstrap.Modal(recordEl);
    },

    destroyed: function () {
        if (this.pollTimer) clearTimeout(this.pollTimer);
    },

    computed: {
        onlineMonitors: function () {
            // 与在线工具保持一致：内置探针与“本机 master”等价，排除在“执行节点”下拉里
            return (this.monitors || []).filter(function (m) {
                const name = (m.name || "").trim().toLowerCase();
                return m.online && name !== "builtin" && name !== "内置探针";
            });
        },
        historyFiltered: function () {
            const kw = (this.historyKw || "").toLowerCase().trim();
            if (!kw) return this.history.list;
            return this.history.list.filter(function (i) {
                return ((i.name || "") + " " + (i.url || "") + " " + (i.monitor || "") + " " + (i.clientName || "")).toLowerCase().indexOf(kw) !== -1;
            });
        },
        savedFiltered: function () {
            const kw = (this.savedKw || "").toLowerCase().trim();
            if (!kw) return this.saved.list;
            return this.saved.list.filter(function (i) {
                return ((i.name || "") + " " + (i.url || "") + " " + (i.folder || "") + " " + (i.note || "")).toLowerCase().indexOf(kw) !== -1;
            });
        },
    },

    methods: {
        /* ---------------- 标签页 ---------------- */
        getNowReqList: function (openId) {
            const t = this;
            common.AjaxGet(t.nowReqList.api, function (data) {
                if (data.code !== 0) return;
                t.nowReqList.list = data.data || [];
                if (t.nowReqList.list.length === 0) {
                    t.createTab();
                    return;
                }
                let id = openId && t.nowReqList.list.some(function (x) { return x.id === openId; }) ? openId : t.nowReqList.list[0].id;
                t.nowReqList.list.forEach(function (x) { x.isNow = x.id === id; });
                t.param.tabId = id;
                t.getNow();
            });
        },

        refreshTabsOnly: function () {
            const t = this;
            common.AjaxGet(t.nowReqList.api, function (data) {
                if (data.code !== 0) return;
                const active = t.param.tabId;
                t.nowReqList.list = data.data || [];
                t.nowReqList.list.forEach(function (x) { x.isNow = x.id === active; });
            });
        },

        createTab: function () {
            const t = this;
            common.AjaxPost("/api/requester/create/tab", {}, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "新建请求失败"); return; }
                t.getNowReqList(data.data.id);
            });
        },

        openTab: function (id) {
            const t = this;
            if (!id) return;
            t.param.tabId = id;
            t.nowReqList.list.forEach(function (x) { x.isNow = x.id === id; });
            t.getNow();
        },

        closeTab: function (id) {
            const t = this;
            common.AjaxPost("/api/requester/close/tab/" + id, {}, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "关闭标签失败"); return; }
                const wasActive = t.param.tabId === id;
                let idx = -1;
                t.nowReqList.list.forEach(function (x, i) { if (x.id === id) idx = i; });
                if (idx !== -1) t.nowReqList.list.splice(idx, 1);
                if (t.nowReqList.list.length === 0) { t.getNowReqList(); return; }
                if (wasActive) {
                    const next = t.nowReqList.list[Math.min(idx, t.nowReqList.list.length - 1)];
                    t.openTab(next.id);
                }
            });
        },

        getNow: function () {
            const t = this;
            if (!t.param.tabId) return;
            if (t.pollTimer) { clearTimeout(t.pollTimer); t.pollTimer = null; }
            t.remoteTask = null;
            common.AjaxGet("/api/requester/data/" + t.param.tabId, function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取请求失败");
                    return;
                }
                const d = data.data || {};
                t.param.tabId = d.tabId || d.id || t.param.tabId;
                t.param.savedId = d.savedId || "";
                t.param.monitor = d.monitor || "";
                t.param.name = d.name || "新建请求";
                t.param.note = d.note || "";
                t.param.method = d.method || "GET";
                t.param.url = d.url || "";
                t.param.userAgent = d.userAgent || "";
                t.param.timeoutMs = d.timeoutMs || 15000;
                t.param.insecureTLS = !!d.insecureTLS;
                t.param.headerRows = reqRows(d.header);
                t.param.queryRows = reqRows(d.query);
                t.param.bodyType = d.bodyType || "none";
                t.param.bodyJson = d.bodyJson || "";
                t.param.bodyText = d.bodyText || "";
                t.param.bodyXml = d.bodyXml || "";
                t.param.bodyFormRows = reqRows(d.bodyFormData);
                t.param.bodyXWWRows = reqRows(d.bodyFromUrlEncoded);
                t.resp = {};
                t.respTab = "body";
                t.editTab = "header";
            });
        },

        /* ---------------- 执行 ---------------- */
        payload: function () {
            const p = this.param;
            return {
                reqId: p.tabId,
                tabId: p.tabId,
                savedId: p.savedId,
                monitor: p.monitor,
                name: (p.name || "").trim(),
                note: (p.note || "").trim(),
                method: p.method,
                url: (p.url || "").trim(),
                userAgent: (p.userAgent || "").trim(),
                header: reqMap(p.headerRows),
                query: reqMap(p.queryRows),
                bodyType: p.bodyType,
                bodyJson: p.bodyJson || "",
                bodyText: p.bodyText || "",
                bodyXml: p.bodyXml || "",
                bodyFormData: reqMap(p.bodyFormRows),
                bodyXWWWForm: reqMap(p.bodyXWWRows),
                timeoutMs: Number(p.timeoutMs) || 0,
                insecureTLS: !!p.insecureTLS,
            };
        },

        execute: function () {
            const t = this;
            if (t.sending) return;
            if (!t.param.url) { UI.toast("请填写请求地址"); return; }

            t.sending = true;
            t.remoteTask = null;
            t.resp = {};
            const tabID = t.param.tabId;

            common.AjaxPost("/api/requester/execute", t.payload(), function (data) {
                if (data.code !== 0) {
                    t.sending = false;
                    UI.toast(data.msg || "请求失败");
                    return;
                }
                const out = data.data || {};
                if (out.mode === "remote") {
                    t.remoteTask = { taskId: out.taskId, monitor: out.monitor, status: "pending", tabId: tabID };
                    t.pollTask(out.taskId, tabID);
                    return;
                }
                t.sending = false;
                t.resp = out;
                t.refreshTabsOnly();
                t.loadHistory();
            }, function () {
                t.sending = false;
                UI.toast("请求失败，请检查网络后重试");
            });
        },

        pollTask: function (taskId, tabID) {
            const t = this;
            common.AjaxGet("/api/requester/task/" + taskId, function (data) {
                if (data.code !== 0) {
                    t.sending = false;
                    t.remoteTask = null;
                    UI.toast(data.msg || "读取探针任务失败");
                    return;
                }
                const task = data.data || {};
                if (task.status === "pending") {
                    t.pollTimer = setTimeout(function () { t.pollTask(taskId, tabID); }, 600);
                    return;
                }

                t.sending = false;
                t.remoteTask = null;
                if (task.record) {
                    if (t.param.tabId === tabID) { t.resp = task.record; t.respTab = "body"; }
                } else {
                    UI.toast(task.error || "探针执行失败");
                    if (t.param.tabId === tabID) t.resp = { error: task.error || "探针执行失败" };
                }
                t.refreshTabsOnly();
                t.loadHistory();
            }, function () {
                t.sending = false;
                t.remoteTask = null;
                UI.toast("读取探针任务失败");
            });
        },

        /* ---------------- 历史记录 ---------------- */
        loadHistory: function () {
            const t = this;
            t.history.loading = true;
            common.AjaxGet("/api/requester/history/list?limit=300", function (data) {
                t.history.loading = false;
                if (data.code === 0) t.history.list = data.data || [];
            }, function () { t.history.loading = false; });
        },

        openRecord: function (id) {
            const t = this;
            common.AjaxGet("/api/requester/history/get/" + id, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "读取记录失败"); return; }
                t.recordDetail = data.data || {};
                t.recordTab = "body";
                if (t.recordModal) t.recordModal.show();
            }, function () { UI.toast("读取记录失败"); });
        },

        deleteHistory: function (id) {
            const t = this;
            UI.confirm("删除请求记录", "删除后不可恢复，确定删除这条记录？", function () {
                common.AjaxPost("/api/requester/history/delete/" + id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    t.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearHistory: function () {
            const t = this;
            UI.confirm("清空请求记录", "将删除全部请求记录，且不可恢复。确定继续？", function () {
                common.AjaxPost("/api/requester/history/clear", {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    t.history.list = [];
                    t.loadHistory();
                    UI.toast("请求记录已清空");
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        deleteRecordDetail: function () {
            const t = this;
            if (!t.recordDetail.id) return;
            UI.confirm("删除请求记录", "删除后不可恢复，确定删除？", function () {
                common.AjaxPost("/api/requester/history/delete/" + t.recordDetail.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    if (t.recordModal) t.recordModal.hide();
                    t.recordDetail = {};
                    t.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        loadRecordAsTab: function () {
            const t = this;
            if (!t.recordDetail.id) return;
            common.AjaxPost("/api/requester/history/open/" + t.recordDetail.id, {}, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "恢复失败"); return; }
                if (t.recordModal) t.recordModal.hide();
                t.getNowReqList(data.data.tabId);
                UI.toast("已恢复为新标签");
            }, function () { UI.toast("恢复失败"); });
        },

        /* ---------------- 保存的请求 ---------------- */
        loadSaved: function () {
            const t = this;
            t.saved.loading = true;
            common.AjaxGet("/api/requester/saved/list?limit=300", function (data) {
                t.saved.loading = false;
                if (data.code !== 0) return;
                t.saved.list = data.data || [];
                // 保存请求可能已被删除，标签上的 savedId 需要同步清掉，否则再次保存会报“不存在”
                if (t.param.savedId && !t.saved.list.some(function (x) { return x.id === t.param.savedId; })) {
                    t.param.savedId = "";
                }
            }, function () { t.saved.loading = false; });
        },

        openSaved: function (id) {
            const t = this;
            common.AjaxPost("/api/requester/saved/open/" + id, {}, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "打开失败"); return; }
                t.getNowReqList(data.data.tabId);
            }, function () { UI.toast("打开失败"); });
        },

        deleteSaved: function (item) {
            const t = this;
            if (!item) return;
            UI.confirm("删除保存的请求", "删除后不可恢复，确定删除「" + (item.name || "") + "」？", function () {
                common.AjaxPost("/api/requester/saved/delete/" + item.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    if (t.param.savedId === item.id) t.param.savedId = "";
                    t.loadSaved();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        deleteCurrentSaved: function () {
            const t = this;
            if (!t.param.savedId) return;
            const hit = t.saved.list.filter(function (x) { return x.id === t.param.savedId; })[0];
            t.deleteSaved(hit || { id: t.param.savedId, name: t.param.name });
        },

        openSaveModal: function (asNew) {
            const t = this;
            const current = t.saved.list.filter(function (x) { return x.id === t.param.savedId; })[0];
            // 只有当前标签确实对应一条仍存在的保存请求时才进入“更新”模式
            const editId = (!asNew && current) ? current.id : "";
            t.saveForm = {
                id: editId,
                name: t.param.name || "新建请求",
                folder: current ? (current.folder || "") : "",
                note: t.param.note || "",
            };
            t.savingRequest = false;
            if (t.saveModal) t.saveModal.show();
        },

        submitSave: function (asNew) {
            const t = this;
            const name = (t.saveForm.name || "").trim();
            if (!name) { UI.toast("请填写请求名称"); return; }
            const payload = t.payload();
            payload.id = asNew ? "" : (t.saveForm.id || "");
            payload.name = name;
            payload.folder = (t.saveForm.folder || "").trim();
            payload.note = (t.saveForm.note || "").trim();
            payload.tabId = t.param.tabId;

            t.savingRequest = true;
            common.AjaxPost("/api/requester/saved/save", payload, function (data) {
                t.savingRequest = false;
                if (data.code !== 0) { UI.toast(data.msg || "保存失败"); return; }
                const saved = data.data || {};
                t.param.savedId = saved.id || "";
                t.param.name = saved.name || name;
                t.param.note = saved.note || payload.note;
                if (t.saveModal) t.saveModal.hide();
                t.loadSaved();
                t.refreshTabsOnly();
                UI.toast("已保存");
            }, function () {
                t.savingRequest = false;
                UI.toast("保存失败");
            });
        },

        /* ---------------- 通用 ---------------- */
        loadMonitors: function () {
            const t = this;
            common.AjaxGet("/api/monitor/list", function (data) {
                if (data.code === 0) t.monitors = data.data || [];
            });
        },

        refreshSide: function () {
            this.loadHistory();
            this.loadSaved();
            this.loadMonitors();
        },

        addRow: function (kind) {
            const arr = this.param[kind];
            if (arr) arr.push({ k: "", v: "" });
        },

        removeRow: function (kind, i) {
            const arr = this.param[kind];
            if (!arr) return;
            if (arr.length === 1) arr.splice(i, 1, { k: "", v: "" });
            else arr.splice(i, 1);
        },

        joinHeader: function (v) {
            if (Array.isArray(v)) return v.join(", ");
            return v == null ? "" : String(v);
        },

        methodClass: function (m) {
            const v = (m || "GET").toLowerCase();
            return v === "delete" ? "delete" : v;
        },

        copyResp: function () {
            UI.copy(this.resp.respBody || "");
        },

        openGlobalParamModal: function () {
            $("#globalParamModal").modal("show");
        },
    },
});

app.mount('#app');
