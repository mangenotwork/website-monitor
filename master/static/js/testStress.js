const { createApp } = Vue;
const common = new Utils;

const STRESS_CONFIG_KEY = "wm.stress.config";
const STRESS_JOB_KEY = "wm.stress.lastJob";

function stressRows(map) {
    const rows = [];
    if (map) {
        Object.keys(map).forEach(function (k) { rows.push({ k: k, v: map[k] }); });
    }
    if (rows.length === 0) rows.push({ k: "", v: "" });
    return rows;
}

function stressMap(rows) {
    const out = {};
    (rows || []).forEach(function (row) {
        const key = (row.k || "").trim();
        if (key) out[key] = row.v == null ? "" : String(row.v);
    });
    return out;
}

// 本地保存的是 [{k,v}] 行，旧版本也可能存过 map，这里两种都兼容。
function stressRowsFromSaved(value) {
    if (Array.isArray(value)) {
        const rows = value.map(function (r) { return { k: r.k || "", v: r.v || "" }; });
        return rows.length ? rows : [{ k: "", v: "" }];
    }
    return stressRows(stressMap(value));
}

function stressDefaultConfig() {
    return {
        url: "",
        method: "GET",
        header: [{ k: "", v: "" }],
        query: [{ k: "", v: "" }],
        bodyType: "none",
        bodyJson: "",
        bodyText: "",
        bodyForm: [{ k: "", v: "" }],
        concurrency: 10,
        durationSec: 30,
        rampSec: 0,
        qps: 0,
        timeoutMs: 10000,
        maxRequests: 0,
        expectStatus: "2xx",
        insecureTLS: false,
    };
}

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            meta: {
                methods: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"],
                bodyTypes: ["none", "json", "x-www-form-urlencoded", "text", "xml"],
                maxConcurrency: 200,
                maxDurationSec: 1800,
                maxQPS: 1000,
                maxRequests: 1000000,
                maxTimeoutMs: 60000,
                defaultTimeoutMs: 10000,
                maxRunning: 2,
            },
            config: stressDefaultConfig(),
            monitors: [],
            exec: { mode: "local", nodes: [] }, // local=master 本机，probes=选中的探针并发

            live: null,
            jobId: "",
            polling: false,
            pollTimer: null,
            starting: false,
            stopping: false,
            chartHover: null,

            history: [],
            selectedRun: null,
            viewingHistory: false,
            historySeq: 0,
        };
    },

    created: function () {
        const t = this;
        t.mail.getInfo();
        t.loadMeta();
        t.restoreConfig();
        t.loadHistory();
        t.resumeLastJob();
        t.loadMonitors();
    },

    destroyed: function () {
        if (this.pollTimer) clearTimeout(this.pollTimer);
    },

    methods: {
        /* ---------------- 元数据与配置 ---------------- */
        loadMeta: function () {
            const t = this;
            common.AjaxGet("/api/stress/meta", function (data) {
                if (data.code !== 0 || !data.data) return;
                t.meta = Object.assign({}, t.meta, data.data);
            });
        },

        restoreConfig: function () {
            const t = this;
            try {
                const raw = localStorage.getItem(STRESS_CONFIG_KEY);
                if (!raw) return;
                const saved = JSON.parse(raw);
                const next = stressDefaultConfig();
                Object.keys(next).forEach(function (key) {
                    if (saved[key] !== undefined) next[key] = saved[key];
                });
                next.header = stressRowsFromSaved(saved.header);
                next.query = stressRowsFromSaved(saved.query);
                next.bodyForm = stressRowsFromSaved(saved.bodyForm);
                t.config = next;
            } catch (e) { /* 忽略损坏的本地配置 */ }
        },

        saveConfig: function () {
            try { localStorage.setItem(STRESS_CONFIG_KEY, JSON.stringify(this.config)); } catch (e) { }
        },

        resetConfig: function () {
            this.config = stressDefaultConfig();
            this.saveConfig();
            UI.toast("参数已重置");
        },

        addRow: function (kind) {
            if (!this.config[kind]) return;
            this.config[kind].push({ k: "", v: "" });
        },

        removeRow: function (kind, i) {
            const arr = this.config[kind];
            if (!arr) return;
            if (arr.length === 1) arr.splice(i, 1, { k: "", v: "" });
            else arr.splice(i, 1);
        },

        configPayload: function () {
            const c = this.config;
            return {
                url: (c.url || "").trim(),
                method: c.method,
                header: stressMap(c.header),
                query: stressMap(c.query),
                bodyType: c.bodyType,
                bodyJson: c.bodyJson || "",
                bodyText: c.bodyText || "",
                bodyForm: stressMap(c.bodyForm),
                concurrency: Number(c.concurrency) || 0,
                durationSec: Number(c.durationSec) || 0,
                rampSec: Number(c.rampSec) || 0,
                qps: Number(c.qps) || 0,
                timeoutMs: Number(c.timeoutMs) || 0,
                maxRequests: Number(c.maxRequests) || 0,
                expectStatus: (c.expectStatus || "").trim(),
                insecureTLS: !!c.insecureTLS,
                // 执行节点：多选探针时按节点分摊并发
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
        startRun: function () {
            const t = this;
            const payload = t.configPayload();
            if (!payload.url) { UI.toast("请填写请求地址"); return; }
            if (payload.concurrency < 1 || payload.concurrency > t.meta.maxConcurrency) {
                UI.toast("并发数需在 1-" + t.meta.maxConcurrency + " 之间");
                return;
            }
            if (payload.durationSec < 1 || payload.durationSec > t.meta.maxDurationSec) {
                UI.toast("持续时间需在 1-" + t.meta.maxDurationSec + " 秒之间");
                return;
            }
            if (t.exec.mode === "probes" && (t.exec.nodes || []).length === 0) {
                UI.toast("请至少选择一个探针，或切回“master 本机”");
                return;
            }

            t.starting = true;
            common.AjaxPost("/api/stress/start", payload, function (data) {
                t.starting = false;
                if (data.code !== 0) { UI.toast(data.msg || "启动失败"); return; }

                t.live = data.data;
                t.jobId = t.live.jobId;
                t.selectedRun = null;
                t.viewingHistory = false;
                t.chartHover = null;
                t.saveConfig();
                try { localStorage.setItem(STRESS_JOB_KEY, t.jobId); } catch (e) { }
                t.startPolling();
                UI.toast("压测已启动");
            }, function () {
                t.starting = false;
                UI.toast("启动失败，请检查网络后重试");
            });
        },

        stopRun: function () {
            const t = this;
            if (!t.jobId) return;
            t.stopping = true;
            common.AjaxPost("/api/stress/stop/" + t.jobId, {}, function (data) {
                t.stopping = false;
                if (data.code !== 0) { UI.toast(data.msg || "停止失败"); return; }
                UI.toast("已请求停止，等待收尾");
            }, function () {
                t.stopping = false;
                UI.toast("停止失败");
            });
        },

        startPolling: function () {
            const t = this;
            t.polling = true;
            if (t.pollTimer) clearTimeout(t.pollTimer);
            t.pollTimer = setTimeout(function () { t.pollStatus(); }, 400);
        },

        pollStatus: function () {
            const t = this;
            if (!t.jobId || !t.polling) return;
            const jobID = t.jobId;
            common.AjaxGet("/api/stress/status/" + jobID, function (data) {
                if (jobID !== t.jobId) return;
                if (data.code !== 0) {
                    t.polling = false;
                    t.live = null;
                    UI.toast(data.msg || "读取压测进度失败");
                    try { localStorage.removeItem(STRESS_JOB_KEY); } catch (e) { }
                    return;
                }

                t.live = data.data;
                if (t.live.done) {
                    t.polling = false;
                    try { localStorage.removeItem(STRESS_JOB_KEY); } catch (e) { }
                    UI.toast(t.live.status === "stopped" ? "压测已停止" : "压测已完成");
                    // 报告由任务结束回调异步写库，稍等再刷新历史
                    setTimeout(function () { t.loadHistory(); }, 500);
                    return;
                }
                t.pollTimer = setTimeout(function () { t.pollStatus(); }, 1000);
            }, function () {
                if (jobID !== t.jobId) return;
                t.polling = false;
                UI.toast("读取压测进度失败");
            });
        },

        resumeLastJob: function () {
            const t = this;
            let last = "";
            try { last = localStorage.getItem(STRESS_JOB_KEY) || ""; } catch (e) { }
            if (!last) return;

            common.AjaxGet("/api/stress/status/" + last, function (data) {
                if (data.code !== 0 || !data.data) {
                    try { localStorage.removeItem(STRESS_JOB_KEY); } catch (e) { }
                    return;
                }
                t.live = data.data;
                t.jobId = data.data.jobId;
                if (t.live.status === "running") {
                    t.startPolling();
                    UI.toast("已恢复未完成的压测任务");
                } else {
                    // 已结束的任务保留在页面上供查看，但下次刷新不再重复恢复
                    try { localStorage.removeItem(STRESS_JOB_KEY); } catch (e) { }
                }
            });
        },

        /* ---------------- 历史报告 ---------------- */
        loadHistory: function () {
            const t = this;
            const seq = t.historySeq = t.historySeq + 1;
            common.AjaxGet("/api/stress/runs?limit=30", function (data) {
                if (seq !== t.historySeq) return;
                if (data.code !== 0) return;
                t.history = data.data || [];
                if (t.selectedRun && !t.history.some(function (h) { return h.id === t.selectedRun.id; })) {
                    t.selectedRun = null;
                    t.viewingHistory = false;
                }
            });
        },

        openRun: function (id) {
            const t = this;
            const seq = t.historySeq = t.historySeq + 1;
            common.AjaxGet("/api/stress/run/" + id, function (data) {
                if (seq !== t.historySeq) return;
                if (data.code !== 0) { UI.toast(data.msg || "加载报告失败"); return; }
                t.selectedRun = data.data;
                t.viewingHistory = true;
                t.chartHover = null;
            }, function () { UI.toast("加载报告失败"); });
        },

        backToLive: function () {
            this.viewingHistory = false;
            this.selectedRun = null;
            this.chartHover = null;
        },

        deleteRun: function (h) {
            const t = this;
            if (!h) return;
            UI.confirm("删除压测报告", "确定删除这份压力测试报告？", function () {
                common.AjaxPost("/api/stress/run/del/" + h.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    UI.toast("报告已删除");
                    if (t.selectedRun && t.selectedRun.id === h.id) {
                        t.selectedRun = null;
                        t.viewingHistory = false;
                    }
                    t.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearHistory: function () {
            const t = this;
            UI.confirm("清空历史报告", "将删除全部压力测试报告，且不可恢复。确定继续？", function () {
                common.AjaxPost("/api/stress/runs/clear", {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    UI.toast("历史报告已清空");
                    t.history = [];
                    t.selectedRun = null;
                    t.viewingHistory = false;
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        historySuccessRate: function (h) {
            if (!h || !h.total) return "0.00";
            return ((h.success / h.total) * 100).toFixed(2);
        },

        /* ---------------- 展示计算 ---------------- */
        statusLabel: function (status) {
            if (status === "running") return "运行中";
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

        fmtNum: function (n) {
            const v = Number(n);
            if (!isFinite(v)) return "0";
            if (v >= 1000) return Math.round(v).toString();
            return String(parseFloat(v.toFixed(1)));
        },

        fmtMs: function (n) {
            const v = Number(n);
            if (!isFinite(v)) return "0";
            return String(parseFloat(v.toFixed(2)));
        },

        fmtDuration: function (ms) {
            const v = Number(ms) || 0;
            if (v < 1000) return v + "ms";
            if (v < 60000) return (v / 1000).toFixed(1) + "s";
            const m = Math.floor(v / 60000);
            const s = Math.round((v % 60000) / 1000);
            return m + "m" + (s < 10 ? "0" : "") + s + "s";
        },

        fmtSize: function (n) {
            const v = Number(n) || 0;
            if (v < 1024) return v + " B";
            if (v < 1024 * 1024) return (v / 1024).toFixed(1) + " KB";
            return (v / 1024 / 1024).toFixed(1) + " MB";
        },

        fmtTime: function (ts) { return UI.fmtTime(ts); },

        progressPct: function () {
            const r = this.report;
            if (!r) return 0;
            if (!this.liveRunning || this.viewingHistory) return 100;
            const duration = Number(r.config && r.config.durationSec) || 0;
            if (duration <= 0) return 0;
            const pct = ((r.elapsedMs || 0) / (duration * 1000)) * 100;
            return Math.max(0, Math.min(100, pct));
        },

        progressClass: function () {
            if (!this.report) return "";
            if (this.displayStatus === "finished") return "done";
            if (this.displayStatus === "stopped") return "stop";
            return "";
        },

        // 图表 hover：把鼠标横坐标换算成最近的秒级窗口
        onChartHover: function (evt) {
            const buckets = this.chartBuckets;
            if (!buckets.length) { this.chartHover = null; return; }
            const rect = evt.currentTarget.getBoundingClientRect();
            if (!rect.width) return;
            const ratio = Math.max(0, Math.min(1, (evt.clientX - rect.left) / rect.width));
            const index = buckets.length === 1 ? 0 : Math.round(ratio * (buckets.length - 1));
            this.chartHover = { index: index };
        },

        clearChartHover: function () { this.chartHover = null; },

        pointsFor: function (key) {
            const buckets = this.chartBuckets;
            if (!buckets.length) return "";
            let max = 0;
            buckets.forEach(function (b) { if (b[key] > max) max = b[key]; });
            if (max <= 0) {
                // 全为 0 时画一条基线，避免图表空着
                return buckets.length === 1 ? "500,130 500,130" :
                    buckets.map(function (b, i) {
                        const x = (i / (buckets.length - 1)) * 1000;
                        return x.toFixed(1) + ",130";
                    }).join(" ");
            }
            const points = buckets.map(function (b, i) {
                const x = buckets.length === 1 ? 500 : (i / (buckets.length - 1)) * 1000;
                const y = 130 - (b[key] / max) * 120;
                return x.toFixed(1) + "," + y.toFixed(1);
            }).join(" ");
            // 只有一个秒级窗口时把点重复一次，否则 SVG polyline 画不出线
            return buckets.length === 1 ? points + " " + points : points;
        },
    },

    computed: {
        liveJobRunning: function () {
            return !!(this.live && this.live.status === "running");
        },

        liveRunning: function () {
            return !!(this.live && this.live.status === "running" && !this.viewingHistory);
        },

        report: function () {
            if (this.viewingHistory) return this.selectedRun;
            return this.live;
        },

        reportMetrics: function () {
            const r = this.report;
            return r && r.metrics ? r.metrics : null;
        },

        reportConfig: function () {
            const r = this.report;
            return (r && r.config) ? r.config : this.config;
        },

        reportDurationMs: function () {
            const r = this.report;
            if (!r) return 0;
            if (r.durationMs) return r.durationMs;
            return r.elapsedMs || 0;
        },

        displayStatus: function () {
            return this.report ? this.report.status : "";
        },

        successRateValue: function () {
            const m = this.reportMetrics;
            if (!m || !m.total) return 0;
            return (m.success / m.total) * 100;
        },

        statusCodes: function () {
            const m = this.reportMetrics;
            if (!m || !m.statusCodes) return [];
            return Object.keys(m.statusCodes).map(function (k) {
                return { code: k, count: m.statusCodes[k] };
            }).sort(function (a, b) { return Number(a.code) - Number(b.code); });
        },

        errorTypes: function () {
            const m = this.reportMetrics;
            if (!m || !m.errorTypes) return [];
            return Object.keys(m.errorTypes).map(function (k) {
                return { type: k, count: m.errorTypes[k] };
            }).sort(function (a, b) { return b.count - a.count; });
        },

        // errorLogs 错误明细样本：相同错误已在后端合并，这里按最近出现时间倒序展示
        errorLogs: function () {
            const m = this.reportMetrics;
            if (!m || !Array.isArray(m.errorLogs) || m.errorLogs.length === 0) return [];
            return m.errorLogs.slice().sort(function (a, b) {
                return (Number(b.at) || 0) - (Number(a.at) || 0);
            });
        },

        bodyTypeOptions: function () {
            const labels = {
                none: "无", json: "JSON", "x-www-form-urlencoded": "表单",
                "form-data": "form-data", text: "Text", xml: "XML",
            };
            return (this.meta.bodyTypes || []).map(function (v) {
                return { value: v, label: labels[v] || v };
            });
        },

        chartBuckets: function () {
            const m = this.reportMetrics;
            if (!m || !m.timeline || m.timeline.length === 0) return [];
            const tl = m.timeline;
            const max = 60;
            if (tl.length <= max) {
                return tl.map(function (w) {
                    return {
                        sec: w.second,
                        endSec: w.second,
                        rps: w.rps || w.total || 0,
                        avg: w.avgMs || 0,
                    };
                });
            }

            const step = Math.ceil(tl.length / max);
            const out = [];
            for (let i = 0; i < tl.length; i += step) {
                let total = 0, rps = 0, avgWeighted = 0, sec = tl[i].second;
                const end = Math.min(i + step, tl.length);
                for (let j = i; j < end; j++) {
                    const w = tl[j];
                    total += w.total || 0;
                    rps += w.rps || w.total || 0;
                    avgWeighted += (w.avgMs || 0) * (w.total || 0);
                }
                out.push({
                    sec: sec,
                    endSec: tl[end - 1].second,
                    rps: rps / (end - i),
                    avg: total > 0 ? avgWeighted / total : 0,
                });
            }
            return out;
        },

        rpsPoints: function () { return this.pointsFor("rps"); },
        latencyPoints: function () { return this.pointsFor("avg"); },

        chartMaxRps: function () {
            let max = 0;
            this.chartBuckets.forEach(function (b) { if (b.rps > max) max = b.rps; });
            return max;
        },

        chartMaxLatency: function () {
            let max = 0;
            this.chartBuckets.forEach(function (b) { if (b.avg > max) max = b.avg; });
            return parseFloat(max.toFixed(2));
        },

        chartFirstLabel: function () {
            if (!this.chartBuckets.length) return "";
            return "+" + this.chartBuckets[0].sec + "s";
        },

        chartLastLabel: function () {
            if (!this.chartBuckets.length) return "";
            return "+" + this.chartBuckets[this.chartBuckets.length - 1].sec + "s";
        },

        // 当前 hover 的秒级窗口（索引越界时返回 null，避免报告刷新后残留旧值）
        hoverBucket: function () {
            if (!this.chartHover || !this.chartBuckets.length) return null;
            return this.chartBuckets[this.chartHover.index] || null;
        },

        hoverTimeText: function () {
            const b = this.hoverBucket;
            if (!b) return "";
            if (b.endSec && b.endSec !== b.sec) return "+" + b.sec + "s ~ +" + b.endSec + "s";
            return "+" + b.sec + "s";
        },

        hoverX: function () {
            if (!this.hoverBucket) return 0;
            const n = this.chartBuckets.length;
            if (n <= 1) return 500;
            return (this.chartHover.index / (n - 1)) * 1000;
        },

        hoverYRps: function () {
            const b = this.hoverBucket;
            if (!b) return 130;
            const max = this.chartMaxRps;
            return max > 0 ? 130 - (b.rps / max) * 120 : 130;
        },

        hoverYLatency: function () {
            const b = this.hoverBucket;
            if (!b) return 130;
            const max = this.chartMaxLatency;
            return max > 0 ? 130 - (b.avg / max) * 120 : 130;
        },

        hoverTipStyle: function () {
            // 横向跟随并在两端留出浮层宽度，避免贴边被裁掉
            const pct = Math.max(12, Math.min(88, this.hoverX / 10));
            return { left: pct + "%" };
        },
    },
});

app.mount('#app');
