const { createApp } = Vue;
const common = new Utils;

const CC_CONFIG_KEY = "wm.cc.config";

function ccDefaultConfig() {
    return {
        url: "",
        method: "GET",
        concurrency: 5,
        durationSec: 10,
        qps: 20,
        rampSec: 0,
        maxRequests: 0,
        timeoutMs: 5000,
        insecureTLS: false,
        randomUA: true,
        randomReferer: true,
        cacheBuster: true,
        spoofXFF: false,
        bodyType: "none",
        bodyText: "",
    };
}

// 每行 Key: Value（也允许 =），空行/# 行忽略。
function parseKV(text) {
    const out = {};
    (text || "").split("\n").forEach(function (line) {
        line = line.trim();
        if (!line || line.charAt(0) === "#") return;
        let idx = line.indexOf(":");
        if (idx < 0) idx = line.indexOf("=");
        if (idx <= 0) return;
        const k = line.slice(0, idx).trim();
        const v = line.slice(idx + 1).trim();
        if (k) out[k] = v;
    });
    return out;
}

const app = createApp({
    data() {
        return {
            meta: {
                methods: ["GET", "POST"],
                maxConcurrency: 20,
                maxDurationSec: 60,
                minDurationSec: 5,
                maxQPS: 100,
                maxRequests: 10000,
                defaultConcurrency: 5,
                defaultDurationSec: 10,
                defaultQPS: 20,
                disclaimer: "",
            },
            config: ccDefaultConfig(),
            headerText: "",
            queryText: "",
            confirmed: false,
            live: null,
            jobId: "",
            running: false,
            starting: false,
            stopping: false,
            polling: false,
            pollTimer: null,
            history: [],
            viewingHistory: false,
        };
    },

    computed: {
        liveMetrics: function () {
            return (this.live && this.live.metrics) ? this.live.metrics : null;
        },

        statusText: function () {
            return this.historyStatusText(this.live ? this.live.status : "");
        },

        statusClass: function () {
            return this.historyStatusClass(this.live ? this.live.status : "");
        },

        statusCodes: function () {
            if (!this.liveMetrics || !this.liveMetrics.statusCodes) return [];
            const out = [];
            Object.keys(this.liveMetrics.statusCodes).forEach(function (code) {
                out.push({ code: Number(code), count: this.liveMetrics.statusCodes[code] });
            }, this);
            out.sort(function (a, b) { return b.count - a.count; });
            return out;
        },

        timeline: function () {
            if (!this.liveMetrics || !this.liveMetrics.timeline) return [];
            return this.liveMetrics.timeline;
        },

        verdictClass: function () {
            if (!this.liveMetrics) return "neutral";
            if (this.liveMetrics.blocked > 0) return "warn";
            if (this.liveMetrics.errors > 0 && this.liveMetrics.errors / Math.max(1, this.liveMetrics.total) > 0.5) return "danger";
            return "ok";
        },
    },

    created: function () {
        this.loadMeta();
        this.loadHistory();
        this.restoreConfig();
        this.resumeLastJob();
    },

    unmounted: function () {
        this.stopPoll();
    },

    methods: {
        loadMeta: function () {
            const self = this;
            common.AjaxGet("/api/ccpreflight/meta", function (data) {
                if (data.code !== 0 || !data.data) return;
                self.meta = Object.assign({}, self.meta, data.data);
            }, function () { });
        },

        restoreConfig: function () {
            try {
                const raw = localStorage.getItem(CC_CONFIG_KEY);
                if (!raw) return;
                const saved = JSON.parse(raw);
                const next = ccDefaultConfig();
                Object.keys(next).forEach(function (k) {
                    if (saved[k] !== undefined) next[k] = saved[k];
                });
                this.config = next;
                this.headerText = saved.__headerText || "";
                this.queryText = saved.__queryText || "";
            } catch (e) { }
        },

        saveConfig: function () {
            try {
                const c = Object.assign({}, this.config, { __headerText: this.headerText, __queryText: this.queryText });
                localStorage.setItem(CC_CONFIG_KEY, JSON.stringify(c));
            } catch (e) { }
        },

        resetConfig: function () {
            this.config = ccDefaultConfig();
            this.headerText = "";
            this.queryText = "";
            this.confirmed = false;
            this.saveConfig();
            UI.toast("参数已重置");
        },

        startRun: function () {
            const self = this;
            if (self.running || self.starting) return;
            if (!self.confirmed) {
                UI.toast("请先勾选授权确认");
                return;
            }
            const c = self.config;
            if (!c.url || !c.url.trim()) {
                UI.toast("请填写目标 URL");
                return;
            }
            if (c.concurrency < 1 || c.concurrency > self.meta.maxConcurrency) {
                UI.toast("并发需在 1-" + self.meta.maxConcurrency);
                return;
            }
            if (c.durationSec < self.meta.minDurationSec || c.durationSec > self.meta.maxDurationSec) {
                UI.toast("持续时间需在 " + self.meta.minDurationSec + "-" + self.meta.maxDurationSec + " 秒");
                return;
            }
            if (c.qps < 1 || c.qps > self.meta.maxQPS) {
                UI.toast("QPS 需在 1-" + self.meta.maxQPS);
                return;
            }

            const payload = {
                url: c.url.trim(),
                method: c.method,
                concurrency: c.concurrency,
                durationSec: c.durationSec,
                qps: c.qps,
                rampSec: c.rampSec,
                maxRequests: c.maxRequests,
                timeoutMs: c.timeoutMs,
                insecureTLS: c.insecureTLS,
                randomUA: c.randomUA,
                randomReferer: c.randomReferer,
                cacheBuster: c.cacheBuster,
                spoofXFF: c.spoofXFF,
                stopOnBlock: true,
                blockConsecutive: 5,
                bodyType: c.bodyType,
                bodyJson: c.bodyType === "json" ? c.bodyText : "",
                bodyText: c.bodyType === "text" ? c.bodyText : "",
                header: parseKV(self.headerText),
                query: parseKV(self.queryText),
                confirmAuthorized: true,
            };

            self.starting = true;
            self.stopPoll();
            self.viewingHistory = false;
            self.live = null;
            self.saveConfig();
            common.AjaxPost("/api/ccpreflight/start", payload, function (data) {
                self.starting = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "启动失败");
                    return;
                }
                const d = data.data || {};
                self.jobId = d.jobId || "";
                self.running = true;
                self.live = {
                    jobId: self.jobId,
                    status: "running",
                    config: d.config || payload,
                    startAt: Date.now(),
                    endAt: 0,
                    elapsedMs: 0,
                    done: false,
                    metrics: null,
                };
                try { localStorage.setItem("wm.cc.lastJob", self.jobId); } catch (e) { }
                UI.toast(data.msg || "预演已启动");
                self.poll();
            }, function () {
                self.starting = false;
                UI.toast("启动失败，请稍后重试");
            });
        },

        poll: function () {
            const self = this;
            if (!self.jobId) return;
            self.polling = true;
            common.AjaxGet("/api/ccpreflight/status/" + encodeURIComponent(self.jobId), function (data) {
                if (data.code !== 0) {
                    self.stopPoll();
                    self.running = false;
                    UI.toast(data.msg || "读取任务状态失败");
                    return;
                }
                self.live = data.data || self.live;
                if (self.live.status !== "running") {
                    self.stopPoll();
                    self.running = false;
                    self.viewingHistory = false;
                    self.loadHistory();
                    return;
                }
                self.pollTimer = setTimeout(function () { self.poll(); }, 1000);
            }, function () {
                self.pollTimer = setTimeout(function () { self.poll(); }, 2000);
            });
        },

        stopPoll: function () {
            this.polling = false;
            if (this.pollTimer) {
                clearTimeout(this.pollTimer);
                this.pollTimer = null;
            }
        },

        stopRun: function () {
            const self = this;
            if (!self.jobId || self.stopping) return;
            self.stopping = true;
            common.AjaxPost("/api/ccpreflight/stop/" + encodeURIComponent(self.jobId), {}, function (data) {
                self.stopping = false;
                UI.toast(data.msg || (data.code === 0 ? "已停止" : "停止失败"));
            }, function () {
                self.stopping = false;
                UI.toast("停止失败");
            });
        },

        loadHistory: function () {
            const self = this;
            common.AjaxGet("/api/ccpreflight/runs?limit=20", function (data) {
                if (data.code !== 0) return;
                self.history = data.data || [];
            }, function () { });
        },

        openRun: function (id) {
            const self = this;
            if (!id) return;
            common.AjaxGet("/api/ccpreflight/run/" + encodeURIComponent(id), function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取报告失败");
                    return;
                }
                const run = data.data || {};
                self.jobId = run.id || "";
                self.viewingHistory = true;
                self.running = false;
                self.live = {
                    jobId: run.id,
                    status: run.status,
                    config: run.config,
                    startAt: run.startAt,
                    endAt: run.endAt,
                    elapsedMs: run.durationMs,
                    done: true,
                    metrics: run.metrics,
                    stopReason: run.metrics ? run.metrics.stopReason : "",
                };
            }, function () {
                UI.toast("读取报告失败");
            });
        },

        backToLive: function () {
            this.viewingHistory = false;
            this.live = null;
            this.jobId = "";
        },

        deleteRun: function (id) {
            const self = this;
            if (!id) return;
            UI.confirm("删除预演报告", "删除后不可恢复。", function () {
                common.AjaxPost("/api/ccpreflight/run/del/" + encodeURIComponent(id), {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已删除" : "删除失败"));
                    if (data.code === 0) self.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearRuns: function () {
            const self = this;
            if (!self.history.length) return;
            UI.confirm("清空预演报告", "将删除全部历史报告，操作不可恢复。", function () {
                common.AjaxPost("/api/ccpreflight/runs/clear", {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已清空" : "清空失败"));
                    if (data.code === 0) self.loadHistory();
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        resumeLastJob: function () {
            const self = this;
            try {
                const id = localStorage.getItem("wm.cc.lastJob");
                if (!id) return;
                common.AjaxGet("/api/ccpreflight/status/" + encodeURIComponent(id), function (data) {
                    if (data.code !== 0 || !data.data) return;
                    if (data.data.status !== "running") return;
                    self.jobId = id;
                    self.live = data.data;
                    self.running = true;
                    self.poll();
                }, function () { });
            } catch (e) { }
        },

        fmtTime: function (ts) {
            if (!ts) return "—";
            return UI.fmtTime(ts);
        },

        historyStatusText: function (status) {
            switch (status) {
                case "running": return "运行中";
                case "finished": return "已完成";
                case "stopped": return "已停止";
                case "error": return "异常";
                default: return status || "—";
            }
        },

        historyStatusClass: function (status) {
            switch (status) {
                case "running": return "info";
                case "finished": return "ok";
                case "stopped": return "warn";
                case "error": return "danger";
                default: return "neutral";
            }
        },
    },
});

app.mount("#app");
