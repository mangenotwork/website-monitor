const { createApp } = Vue;
const common = new Utils;

const NMAP_JOB_KEY = "wm.nmap.lastJob";

function nmapDefaultForm() {
    return {
        targets: "",
        ports: "",
        profile: "service",
        technique: "connect",
        scripts: "",
        timeoutMs: 300000,
        confirmAuthorized: false,
    };
}

const app = createApp({
    data() {
        return {
            form: nmapDefaultForm(),
            execMode: "local",
            selectedMonitors: [],
            monitors: [],
            capability: { items: [], allowedScripts: false, binary: "nmap", configured: "nmap", found: false, tried: [], installHints: {} },
            scriptAllowed: null,
            capLoading: false,
            report: null,
            jobId: "",
            running: false,
            starting: false,
            polling: false,
            pollTimer: null,
            history: [],
            viewingHistory: false,
            scriptOpen: {},
        };
    },

    computed: {
        needScripts: function () {
            return this.form.profile === "script" || this.form.profile === "full";
        },

        // localAvailable 本机（master）是否找到可用 nmap；用于页面顶部提示与安装说明。
        localAvailable: function () {
            const items = this.capability.items || [];
            for (let i = 0; i < items.length; i++) {
                if (items[i].local) return !!items[i].available;
            }
            // 还没检测过时不要误报「不可用」。
            return !items.length;
        },

        hosts: function () {
            if (!this.report || !this.report.result || !this.report.result.hosts) return [];
            return this.report.result.hosts;
        },

        totals: function () {
            const t = { ports: 0, open: 0, services: 0, versions: 0 };
            this.hosts.forEach(function (h) {
                (h.ports || []).forEach(function (p) {
                    t.ports++;
                    if (p.state === "open") t.open++;
                    if (p.service) t.services++;
                    if (p.product || p.version) t.versions++;
                });
            });
            return t;
        },

        statusText: function () {
            return this.historyStatusText(this.report ? this.report.status : "");
        },

        statusClass: function () {
            return this.historyStatusClass(this.report ? this.report.status : "");
        },
    },

    created: function () {
        this.loadMonitors();
        this.loadCapability();
        this.loadHistory();
        this.resumeLastJob();
    },

    unmounted: function () {
        this.stopPoll();
    },

    methods: {
        loadMonitors: function () {
            const self = this;
            common.AjaxGet("/api/monitor/list", function (data) {
                if (data.code !== 0) return;
                self.monitors = (data.data || []).filter(function (m) {
                    const name = (m.name || "").trim().toLowerCase();
                    return m.online && name !== "builtin" && name !== "内置探针";
                });
            }, function () { });
        },

        loadCapability: function (refresh) {
            const self = this;
            let url = "/api/tool/nmap/capability";
            if (refresh === true) url += "?refresh=1";
            self.capLoading = true;
            common.AjaxGet(url, function (data) {
                self.capLoading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "节点检测失败");
                    return;
                }
                self.capability = data.data || self.capability;
                self.scriptAllowed = !!self.capability.allowedScripts;
                // 检测结束仍不可用时给出可操作提示（安装说明在页面里常驻展示）。
                if (self.localAvailable === false) {
                    UI.toast("未找到可用的 nmap：请按页面安装说明安装，或配置 nmap.binary 后重新检测");
                }
            }, function () {
                self.capLoading = false;
                UI.toast("节点检测失败");
            });
        },

        startScan: function () {
            const self = this;
            if (self.starting || self.running) return;
            if (!self.form.confirmAuthorized) {
                UI.toast("请先勾选授权确认");
                return;
            }
            if (!self.form.targets || !self.form.targets.trim()) {
                UI.toast("请填写目标");
                return;
            }
            if (self.execMode === "probes" && !self.selectedMonitors.length) {
                UI.toast("请至少选择一个探针，或切回 master 本机");
                return;
            }
            if (self.needScripts && self.scriptAllowed === false) {
                UI.toast("NSE 脚本默认关闭：请在 app.yaml 开启 nmap.allowScripts 并重启 master");
                return;
            }

            const scripts = (self.form.scripts || "").split(/[,，\s]+/).filter(function (v) { return v; });
            const payload = {
                targets: self.form.targets,
                ports: self.form.ports,
                profile: self.form.profile,
                technique: self.form.technique,
                scripts: scripts,
                timeoutMs: Number(self.form.timeoutMs) || 0,
                monitors: self.execMode === "probes" ? self.selectedMonitors.slice() : [],
                confirmAuthorized: true,
            };

            self.starting = true;
            self.stopPoll();
            self.viewingHistory = false;
            self.report = null;
            common.AjaxPost("/api/tool/nmap/scan", payload, function (data) {
                self.starting = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "启动失败");
                    return;
                }
                const d = data.data || {};
                self.jobId = d.taskId || "";
                self.running = true;
                self.report = { taskId: self.jobId, status: "pending", config: { targets: payload.targets }, result: null };
                try { localStorage.setItem(NMAP_JOB_KEY, self.jobId); } catch (e) { }
                UI.toast(data.msg || "已启动");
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
            common.AjaxGet("/api/tool/nmap/result?id=" + encodeURIComponent(self.jobId), function (data) {
                if (data.code !== 0) {
                    self.stopPoll();
                    self.running = false;
                    UI.toast(data.msg || "读取任务失败");
                    return;
                }
                self.report = data.data || self.report;
                if (self.report.status !== "pending") {
                    self.stopPoll();
                    self.running = false;
                    self.loadHistory();
                    return;
                }
                self.pollTimer = setTimeout(function () { self.poll(); }, 1500);
            }, function () {
                self.pollTimer = setTimeout(function () { self.poll(); }, 2500);
            });
        },

        stopPoll: function () {
            this.polling = false;
            if (this.pollTimer) {
                clearTimeout(this.pollTimer);
                this.pollTimer = null;
            }
        },

        cancelScan: function () {
            const self = this;
            if (!self.jobId) return;
            UI.confirm("取消深度扫描", "将终止本机 nmap 进程或通知探针停止；已完成的端口结果可能不完整。", function () {
                common.AjaxPost("/api/tool/nmap/cancel?id=" + encodeURIComponent(self.jobId), {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已取消" : "取消失败"));
                }, function () { UI.toast("取消失败"); });
            }, true);
        },

        loadHistory: function () {
            const self = this;
            common.AjaxGet("/api/tool/nmap/runs?limit=20", function (data) {
                if (data.code !== 0) return;
                self.history = data.data || [];
            }, function () { });
        },

        openRun: function (id) {
            const self = this;
            common.AjaxGet("/api/tool/nmap/result?id=" + encodeURIComponent(id), function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取报告失败");
                    return;
                }
                self.report = data.data;
                self.jobId = id;
                self.running = false;
                self.viewingHistory = true;
                self.scriptOpen = {};
            }, function () { UI.toast("读取报告失败"); });
        },

        backToLive: function () {
            this.viewingHistory = false;
            this.report = null;
            this.jobId = "";
        },

        deleteRun: function (id) {
            const self = this;
            if (!id) return;
            UI.confirm("删除扫描报告", "删除后不可恢复。", function () {
                common.AjaxPost("/api/tool/nmap/run/delete/" + encodeURIComponent(id), {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已删除" : "删除失败"));
                    if (data.code === 0) self.loadHistory();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearRuns: function () {
            const self = this;
            if (!self.history.length) return;
            UI.confirm("清空扫描报告", "将删除全部历史报告。", function () {
                common.AjaxPost("/api/tool/nmap/runs/clear", {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已清空" : "清空失败"));
                    if (data.code === 0) self.loadHistory();
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        exportReport: function (format) {
            if (!this.report || !this.report.taskId) return;
            window.location.href = "/api/tool/nmap/report?id=" + encodeURIComponent(this.report.taskId) + "&format=" + format;
        },

        resumeLastJob: function () {
            const self = this;
            try {
                const id = localStorage.getItem(NMAP_JOB_KEY);
                if (!id) return;
                common.AjaxGet("/api/tool/nmap/result?id=" + encodeURIComponent(id), function (data) {
                    if (data.code !== 0 || !data.data) return;
                    if (data.data.status !== "pending") return;
                    self.jobId = id;
                    self.report = data.data;
                    self.running = true;
                    self.poll();
                }, function () { });
            } catch (e) { }
        },

        toggleScript: function (key) {
            this.scriptOpen = Object.assign({}, this.scriptOpen, { [key]: !this.scriptOpen[key] });
        },

        hasScriptOpen: function (address) {
            const keys = Object.keys(this.scriptOpen);
            for (let i = 0; i < keys.length; i++) {
                if (keys[i].indexOf(address + "-") === 0 && this.scriptOpen[keys[i]]) return true;
            }
            return false;
        },

        portStateClass: function (state) {
            if (state === "open") return "ok";
            if (state === "filtered") return "warn";
            if (state === "closed") return "neutral";
            return "neutral";
        },

        fmtTime: function (ts) {
            if (!ts) return "—";
            return UI.fmtTime(ts);
        },

        historyStatusText: function (status) {
            switch (status) {
                case "pending": return "运行中";
                case "done": return "已完成";
                case "error": return "异常";
                case "canceled": return "已取消";
                default: return status || "—";
            }
        },

        historyStatusClass: function (status) {
            switch (status) {
                case "pending": return "info";
                case "done": return "ok";
                case "error": return "danger";
                case "canceled": return "warn";
                default: return "neutral";
            }
        },
    },
});

app.mount("#app");
