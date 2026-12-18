const { createApp } = Vue;
const common = new Utils;

const PEN_CONFIG_KEY = "wm.pentest.config";
const PEN_JOB_KEY = "wm.pentest.lastJob";

const PEN_SEVERITY = {
    high: { label: "高危", cls: "danger" },
    medium: { label: "中危", cls: "warn" },
    low: { label: "低危", cls: "info" },
    info: { label: "信息", cls: "neutral" },
};

const PEN_CATEGORY = {
    sqli: "SQL 注入",
    xss: "XSS",
    path: "敏感路径",
    header: "安全响应头",
    cookie: "Cookie",
    cors: "CORS",
    method: "HTTP 方法",
    info: "信息暴露",
};

const PEN_PHASE = {
    baseline: "基线探测",
    sqli: "SQL 注入检测",
    xss: "XSS 检测",
    paths: "敏感路径探测",
    headers: "安全响应头",
    cors: "CORS 配置",
    methods: "HTTP 方法",
    done: "完成",
};

function penRows(map) {
    const rows = [];
    if (map) Object.keys(map).forEach(function (k) { rows.push({ k: k, v: map[k] }); });
    if (!rows.length) rows.push({ k: "", v: "" });
    return rows;
}

function penMap(rows) {
    const out = {};
    (rows || []).forEach(function (row) {
        const key = (row.k || "").trim();
        if (key) out[key] = row.v == null ? "" : String(row.v);
    });
    return out;
}

function penRowsFromSaved(value) {
    if (Array.isArray(value)) {
        const rows = value.map(function (r) { return { k: r.k || "", v: r.v || "" }; });
        return rows.length ? rows : [{ k: "", v: "" }];
    }
    return penRows(penMap(value));
}

function penDefaultChecks() {
    return ["sqli", "xss", "paths", "headers", "cors", "methods"];
}

function penDefaultConfig() {
    return {
        url: "",
        method: "GET",
        bodyType: "none",
        body: "",
        header: [{ k: "", v: "" }],
        timeoutMs: 10000,
        rate: 5,
        maxRequests: 300,
        checks: penDefaultChecks(),
        insecureTLS: false,
        confirmAuthorized: false,
    };
}

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            meta: {
                checks: [
                    { value: "sqli", label: "SQL 注入", desc: "引号报错回显 + 布尔差异（只检测）" },
                    { value: "xss", label: "反射型 XSS", desc: "唯一标记是否被原样反射" },
                    { value: "paths", label: "敏感路径", desc: ".env/.git/备份/调试端点等有限列表" },
                    { value: "headers", label: "安全响应头", desc: "CSP/XFO/HSTS/Cookie/版本泄露" },
                    { value: "cors", label: "CORS 配置", desc: "任意 Origin 反射与凭据组合" },
                    { value: "methods", label: "HTTP 方法", desc: "TRACE/PUT/DELETE 等高风险方法" },
                ],
                maxRate: 20,
                maxRequests: 1000,
                minRequests: 10,
                maxTimeoutMs: 30000,
                defaultTimeoutMs: 10000,
                defaultRate: 5,
                defaultRequests: 300,
                maxRunning: 2,
                disclaimer: "",
            },
            config: penDefaultConfig(),

            live: null,
            jobId: "",
            polling: false,
            pollTimer: null,
            starting: false,
            stopping: false,

            history: [],
            selectedReport: null,
            viewingHistory: false,
            historySeq: 0,
            monitors: [],
            exec: { mode: "local", nodes: [] }, // local=master 本机，probes=选中的探针并发
        };
    },

    created: function () {
        const t = this;
        t.mail.getInfo();
        t.loadMeta();
        t.loadMonitors();
        t.restoreConfig();
        t.loadHistory();
        t.resumeLastJob();
    },

    destroyed: function () {
        if (this.pollTimer) clearTimeout(this.pollTimer);
    },

    methods: {
        /* ---------------- 配置 ---------------- */
        loadMeta: function () {
            const t = this;
            common.AjaxGet("/api/pentest/meta", function (data) {
                if (data.code !== 0 || !data.data) return;
                const m = data.data;
                if (m.checks && m.checks.length) t.meta.checks = m.checks;
                t.meta.maxRate = m.maxRate || t.meta.maxRate;
                t.meta.maxRequests = m.maxRequests || t.meta.maxRequests;
                t.meta.minRequests = m.minRequests || t.meta.minRequests;
                t.meta.maxTimeoutMs = m.maxTimeoutMs || t.meta.maxTimeoutMs;
                t.meta.defaultTimeoutMs = m.defaultTimeoutMs || t.meta.defaultTimeoutMs;
                t.meta.defaultRate = m.defaultRate || t.meta.defaultRate;
                t.meta.defaultRequests = m.defaultRequests || t.meta.defaultRequests;
                t.meta.maxRunning = m.maxRunning || t.meta.maxRunning;
                t.meta.disclaimer = m.disclaimer || "";
            });
        },

        restoreConfig: function () {
            const t = this;
            try {
                const raw = localStorage.getItem(PEN_CONFIG_KEY);
                if (!raw) return;
                const saved = JSON.parse(raw);
                const next = penDefaultConfig();
                Object.keys(next).forEach(function (key) {
                    if (key === "confirmAuthorized") return; // 授权确认不持久化
                    if (saved[key] !== undefined) next[key] = saved[key];
                });
                next.header = penRowsFromSaved(saved.header);
                if (!Array.isArray(next.checks) || next.checks.length === 0) next.checks = penDefaultChecks();
                t.config = next;
            } catch (e) { }
        },

        saveConfig: function () {
            try {
                const copy = Object.assign({}, this.config);
                delete copy.confirmAuthorized;
                localStorage.setItem(PEN_CONFIG_KEY, JSON.stringify(copy));
            } catch (e) { }
        },

        resetConfig: function () {
            this.config = penDefaultConfig();
            this.saveConfig();
            UI.toast("参数已重置，请重新确认授权");
        },

        addHeaderRow: function () {
            this.config.header.push({ k: "", v: "" });
        },

        removeHeaderRow: function (i) {
            if (this.config.header.length === 1) this.config.header.splice(i, 1, { k: "", v: "" });
            else this.config.header.splice(i, 1);
        },

        payload: function () {
            const c = this.config;
            return {
                url: (c.url || "").trim(),
                method: c.method === "POST" ? "POST" : "GET",
                bodyType: c.method === "POST" ? (c.bodyType || "none") : "none",
                body: c.method === "POST" ? (c.body || "") : "",
                header: penMap(c.header),
                timeoutMs: Number(c.timeoutMs) || 0,
                rate: Number(c.rate) || 0,
                maxRequests: Number(c.maxRequests) || 0,
                checks: c.checks || [],
                insecureTLS: !!c.insecureTLS,
                confirmAuthorized: !!c.confirmAuthorized,
                // 执行节点：多选探针时按检查项轮转切分
                monitors: this.exec.mode === "probes" ? (this.exec.nodes || []) : [],
            };
        },

        // loadMonitors 拉取在线探针列表供“执行节点”多选
        loadMonitors: function () {
            const t = this;
            common.AjaxGet("/api/monitor/list", function (data) {
                if (data.code !== 0) return;
                t.monitors = (data.data || []).filter(function (m) {
                    const name = (m.name || "").trim().toLowerCase();
                    return m.online && name !== "builtin" && name !== "内置探针";
                });
            });
        },

        /* ---------------- 启动 / 停止 / 轮询 ---------------- */
        startScan: function () {
            const t = this;
            if (!t.config.confirmAuthorized) { UI.toast("请先确认已获得目标授权"); return; }
            const body = t.payload();
            if (!body.url) { UI.toast("请填写目标 URL"); return; }
            if (!body.checks.length) { UI.toast("请至少选择一个检查项"); return; }
            if (t.exec.mode === "probes" && (t.exec.nodes || []).length === 0) {
                UI.toast("请至少选择一个探针，或切回“master 本机”");
                return;
            }

            t.starting = true;
            common.AjaxPost("/api/pentest/start", body, function (data) {
                t.starting = false;
                if (data.code !== 0) { UI.toast(data.msg || "启动失败"); return; }
                t.live = data.data;
                t.jobId = t.live.jobId;
                t.selectedReport = null;
                t.viewingHistory = false;
                t.saveConfig();
                try { localStorage.setItem(PEN_JOB_KEY, t.jobId); } catch (e) { }
                t.startPolling();
                UI.toast("扫描已启动");
            }, function () {
                t.starting = false;
                UI.toast("启动失败，请检查网络后重试");
            });
        },

        stopScan: function () {
            const t = this;
            if (!t.jobId) return;
            t.stopping = true;
            common.AjaxPost("/api/pentest/stop/" + t.jobId, {}, function (data) {
                t.stopping = false;
                if (data.code !== 0) { UI.toast(data.msg || "停止失败"); return; }
                UI.toast("已请求停止扫描");
            }, function () {
                t.stopping = false;
                UI.toast("停止失败");
            });
        },

        startPolling: function () {
            const t = this;
            t.polling = true;
            if (t.pollTimer) clearTimeout(t.pollTimer);
            t.pollTimer = setTimeout(function () { t.pollStatus(); }, 300);
        },

        pollStatus: function () {
            const t = this;
            if (!t.jobId || !t.polling) return;
            const jobID = t.jobId;
            common.AjaxGet("/api/pentest/status/" + jobID, function (data) {
                if (jobID !== t.jobId) return;
                if (data.code !== 0) {
                    t.polling = false;
                    t.live = null;
                    UI.toast(data.msg || "读取扫描进度失败");
                    try { localStorage.removeItem(PEN_JOB_KEY); } catch (e) { }
                    return;
                }
                t.live = data.data;
                if (t.live.done) {
                    t.polling = false;
                    try { localStorage.removeItem(PEN_JOB_KEY); } catch (e) { }
                    UI.toast(t.live.status === "stopped" ? "扫描已停止" : "扫描已完成");
                    setTimeout(function () { t.loadHistory(); }, 500);
                    return;
                }
                t.pollTimer = setTimeout(function () { t.pollStatus(); }, 1000);
            }, function () {
                if (jobID !== t.jobId) return;
                t.polling = false;
                UI.toast("读取扫描进度失败");
            });
        },

        resumeLastJob: function () {
            const t = this;
            let last = "";
            try { last = localStorage.getItem(PEN_JOB_KEY) || ""; } catch (e) { }
            if (!last) return;
            common.AjaxGet("/api/pentest/status/" + last, function (data) {
                if (data.code !== 0 || !data.data) {
                    try { localStorage.removeItem(PEN_JOB_KEY); } catch (e) { }
                    return;
                }
                t.live = data.data;
                t.jobId = data.data.jobId;
                if (t.live.status === "running") {
                    t.startPolling();
                    UI.toast("已恢复未完成的扫描任务");
                } else {
                    try { localStorage.removeItem(PEN_JOB_KEY); } catch (e) { }
                }
            });
        },

        /* ---------------- 历史报告 ---------------- */
        loadHistory: function () {
            const t = this;
            const seq = t.historySeq = t.historySeq + 1;
            common.AjaxGet("/api/pentest/runs?limit=30", function (data) {
                if (seq !== t.historySeq || data.code !== 0) return;
                t.history = data.data || [];
                if (t.selectedReport && !t.history.some(function (h) { return h.id === t.selectedReport.id; })) {
                    t.selectedReport = null;
                    t.viewingHistory = false;
                }
            });
        },

        openReport: function (id) {
            const t = this;
            const seq = t.historySeq = t.historySeq + 1;
            common.AjaxGet("/api/pentest/run/" + id, function (data) {
                if (seq !== t.historySeq) return;
                if (data.code !== 0) { UI.toast(data.msg || "加载报告失败"); return; }
                t.selectedReport = data.data;
                t.viewingHistory = true;
            }, function () { UI.toast("加载报告失败"); });
        },

        backToLive: function () {
            this.viewingHistory = false;
            this.selectedReport = null;
        },

        // exportRun 直接触发浏览器下载：md 便于阅读归档，json 便于程序处理
        exportRun: function (id, format) {
            if (!id) return;
            window.location.href = "/api/pentest/export/" + encodeURIComponent(id) + "?format=" + (format || "md");
        },

        exportReport: function (format) {
            const r = this.report;
            if (!r) return;
            if (!this.canExportReport) { UI.toast("扫描结束后才能导出报告"); return; }
            const id = r.id || r.jobId;
            if (!id) { UI.toast("报告 ID 缺失，暂时无法导出"); return; }
            this.exportRun(id, format);
        },

        exportHistoryRun: function (h) {
            if (!h || !h.id) return;
            this.exportRun(h.id, "md");
        },

        deleteReport: function (h) {
            const t = this;
            if (!h) return;
            UI.confirm("删除扫描报告", "确定删除这份渗透测试报告？", function () {
                common.AjaxPost("/api/pentest/run/del/" + h.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    UI.toast("报告已删除");
                    if (t.selectedReport && t.selectedReport.id === h.id) {
                        t.selectedReport = null;
                        t.viewingHistory = false;
                    }
                    t.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearHistory: function () {
            const t = this;
            UI.confirm("清空历史报告", "将删除全部渗透测试报告，且不可恢复。确定继续？", function () {
                common.AjaxPost("/api/pentest/runs/clear", {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    UI.toast("历史报告已清空");
                    t.history = [];
                    t.selectedReport = null;
                    t.viewingHistory = false;
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        /* ---------------- 视图 ---------------- */
        statusLabel: function (status) {
            if (status === "running") return "扫描中";
            if (status === "finished") return "已完成";
            if (status === "stopped") return "已停止";
            if (status === "error") return "异常";
            return "未开始";
        },

        statusClass: function (status) {
            if (status === "finished") return "ok";
            if (status === "stopped") return "warn";
            if (status === "error") return "danger";
            if (status === "running") return "info";
            return "neutral";
        },

        phaseLabel: function (phase) { return PEN_PHASE[phase] || (phase || "—"); },

        categoryLabel: function (cat) { return PEN_CATEGORY[cat] || (cat || "—"); },

        severityLabel: function (s) { return PEN_SEVERITY[s] ? PEN_SEVERITY[s].label : s; },

        severityClass: function (s) { return PEN_SEVERITY[s] ? PEN_SEVERITY[s].cls : "neutral"; },

        fmtDuration: function (ms) {
            const v = Number(ms) || 0;
            if (v < 1000) return v + "ms";
            if (v < 60000) return (v / 1000).toFixed(1) + "s";
            return Math.floor(v / 60000) + "m" + Math.round((v % 60000) / 1000) + "s";
        },

        fmtTime: function (ts) { return UI.fmtTime(ts); },

        progressPct: function () {
            if (!this.report) return 0;
            if (this.viewingHistory || this.displayStatus !== "running") return 100;
            const map = { baseline: 5, sqli: 20, xss: 35, paths: 60, headers: 78, cors: 88, methods: 96, done: 100 };
            return map[this.reportPhase] || 10;
        },

        progressClass: function () {
            if (!this.report) return "";
            if (this.displayStatus === "finished") return "done";
            if (this.displayStatus === "stopped" || this.displayStatus === "error") return "stop";
            return "";
        },
    },

    computed: {
        liveJobRunning: function () {
            return !!(this.live && this.live.status === "running");
        },

        checkOptions: function () {
            return this.meta.checks || [];
        },

        report: function () {
            if (this.viewingHistory) return this.selectedReport;
            return this.live;
        },

        // 历史报告、或已结束的实时任务才能导出（运行中导出只会得到半份结果）
        canExportReport: function () {
            const r = this.report;
            if (!r) return false;
            return this.viewingHistory || r.status !== "running";
        },

        displayStatus: function () {
            return this.report ? this.report.status : "";
        },

        reportPhase: function () {
            return this.report ? (this.report.phase || (this.report.done ? "done" : "baseline")) : "";
        },

        reportTarget: function () {
            if (!this.report) return "";
            return this.report.target || (this.report.config && this.report.config.url) || "";
        },

        reportConfig: function () {
            if (this.report && this.report.config) return this.report.config;
            return this.config;
        },

        reportRequests: function () {
            const r = this.report;
            if (!r) return 0;
            if (r.summary && typeof r.summary.requests === "number") return r.summary.requests;
            return r.requests || 0;
        },

        reportElapsed: function () {
            const r = this.report;
            if (!r) return 0;
            return r.durationMs || r.elapsedMs || 0;
        },

        reportSummary: function () {
            if (!this.report) return null;
            if (this.report.summary) return this.report.summary;
            return null;
        },

        severityCounts: function () {
            const s = this.reportSummary;
            if (s) {
                return {
                    high: s.high || 0, medium: s.medium || 0,
                    low: s.low || 0, info: s.info || 0, total: s.total || 0,
                };
            }
            const counts = { high: 0, medium: 0, low: 0, info: 0, total: 0 };
            (this.report && this.report.findings ? this.report.findings : []).forEach(function (f) {
                counts[f.severity] = (counts[f.severity] || 0) + 1;
                counts.total++;
            });
            return counts;
        },

        sortedFindings: function () {
            const list = (this.report && this.report.findings) ? this.report.findings.slice() : [];
            const rank = { high: 0, medium: 1, low: 2, info: 3 };
            return list.sort(function (a, b) {
                const ra = rank[a.severity] === undefined ? 9 : rank[a.severity];
                const rb = rank[b.severity] === undefined ? 9 : rank[b.severity];
                if (ra !== rb) return ra - rb;
                return (a.title || "").localeCompare(b.title || "");
            });
        },
    },
});

app.mount('#app');
