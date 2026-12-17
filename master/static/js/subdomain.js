const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        return {
            sources: [],
            defaults: [],
            chosen: [],
            form: {
                target: "",
                mode: "standard",
                dict: "medium",
                dictId: "",
                extraLabels: "",
                permute: false,
                recursive: false,
                certSan: true,
                takeover: true,
                concurrency: 40,
                timeoutMs: 1500,
                budgetSec: 300,
                maxCandidates: 6000,
                maxHttpHosts: 200,
                confirmAuthorized: false,
            },
            task: null,
            history: [],
            running: false,
            polling: false,
            pollTimer: null,
            advanced: false,
            stateFilter: "all",
            sourceFilter: "all",
            hideWildcard: false,
            kw: "",
            historyLoading: false,
            selectedHosts: [],
            addMonitorLoading: false,
            diff: null,
            diffLoading: false,
            dicts: [],
            dictForm: { id: "", name: "", content: "" },
            dictBusy: false,
            ignores: [],
        }
    },

    computed: {
        selectedSources: function () {
            return this.chosen || [];
        },

        authorizeRequired: function () {
            const keys = this.selectedSources;
            return keys.indexOf("dict") >= 0 || keys.indexOf("crawl") >= 0 || this.form.permute || this.form.recursive;
        },

        selectedCount: function () {
            return (this.selectedHosts || []).length;
        },

        aliveVisibleCount: function () {
            return this.filteredHosts.filter(function (h) { return h.state === "alive"; }).length;
        },

        allVisibleSelected: function () {
            const alive = this.filteredHosts.filter(function (h) { return h.state === "alive"; });
            if (!alive.length) return false;
            const picked = this.selectedHosts || [];
            for (let i = 0; i < alive.length; i++) {
                if (picked.indexOf(alive[i].host) === -1) return false;
            }
            return true;
        },

        dictLabelCount: function () {
            const raw = (this.dictForm.content || "").trim();
            if (!raw) return 0;
            return raw.split(/[\s,，;；]+/).filter(function (v) { return v.length > 0; }).length;
        },

        canStart: function () {
            if (!this.form.target || !this.form.target.trim()) return false;
            if (!this.selectedSources.length) return false;
            if (this.authorizeRequired && !this.form.confirmAuthorized) return false;
            return !this.running;
        },

        modeHint: function () {
            if (this.form.mode === "quick") {
                return "快速：证书透明度 + 小字典 + 首页/robots，约 5-30 秒（视网络）。";
            }
            return "标准：免费源全开 + 中字典 + 爬虫 + Wayback + 邮件/SRV，约 10 秒-3 分钟；可在高级参数里加预算。";
        },

        taskStatusText: function () {
            if (!this.task) return "";
            return this.historyStatusText(this.task.status);
        },

        taskStatusClass: function () {
            if (!this.task) return "neutral";
            return this.historyStatusClass(this.task.status);
        },

        dnsOnlyCount: function () {
            if (!this.task || !this.task.hosts) return 0;
            return this.task.hosts.filter(function (h) { return h.state === "dns-only"; }).length;
        },

        sourceOptions: function () {
            if (this.sources && this.sources.length) {
                const out = this.sources.map(function (s) { return { key: s.key, label: s.label }; });
                const synthetic = [
                    { key: "recursive", label: "递归" },
                    { key: "cert-san", label: "证书 SAN" },
                    { key: "takeover", label: "接管检测" },
                ];
                const existing = out.map(function (s) { return s.key; });
                synthetic.forEach(function (s) {
                    if (existing.indexOf(s.key) === -1) out.push(s);
                });
                return out;
            }
            return [
                { key: "certspotter", label: "CertSpotter" },
                { key: "crt", label: "crt.sh" },
                { key: "hackertarget", label: "HackerTarget" },
                { key: "wayback", label: "Wayback" },
                { key: "dict", label: "字典枚举" },
                { key: "crawl", label: "网页爬虫" },
                { key: "records", label: "邮件/SRV" },
                { key: "recursive", label: "递归" },
                { key: "cert-san", label: "证书 SAN" },
                { key: "takeover", label: "接管检测" },
            ];
        },

        filteredHosts: function () {
            const all = (this.task && this.task.hosts) ? this.task.hosts : [];
            const state = this.stateFilter;
            const source = this.sourceFilter;
            const wildcard = this.hideWildcard;
            const kw = (this.kw || "").toLowerCase().trim();

            return all.filter(function (h) {
                if (state !== "all" && h.state !== state) return false;
                if (source !== "all") {
                    let hit = false;
                    (h.sources || []).forEach(function (s) { if (s === source) hit = true; });
                    if (!hit) return false;
                }
                if (wildcard && h.wildcard) return false;
                if (kw) {
                    const text = [
                        h.host,
                        h.http && h.http.title,
                        h.http && h.http.server,
                        h.http && h.http.cdn,
                        h.cert && h.cert.subject,
                        h.cert && h.cert.issuer,
                        (h.dns && h.dns.cname || []).join(" "),
                    ].join(" ").toLowerCase();
                    if (text.indexOf(kw) === -1) return false;
                }
                return true;
            });
        },
    },

    created: function () {
        this.loadMeta();
        this.loadHistory();
        this.loadDicts();
    },

    unmounted: function () {
        this.stopPoll();
    },

    methods: {
        fmtTime: function (ts) {
            if (!ts) return "—";
            return UI.fmtTime(ts);
        },

        durationText: function (ms) {
            if (!ms) return "—";
            if (ms < 1000) return ms + "ms";
            return (ms / 1000).toFixed(1) + " 秒";
        },

        applyMode: function (mode) {
            this.form.mode = mode;
            const defaults = (this.defaults && this.defaults.length) ? this.defaults : this.sourceOptions.map(function (s) { return s.key; });
            if (mode === "quick") {
                const quick = ["certspotter", "hackertarget", "dict", "crawl", "site-data"];
                this.chosen = quick.filter(function (k) { return defaults.indexOf(k) >= 0; });
                this.form.dict = "small";
                this.form.budgetSec = 180;
                this.form.maxCandidates = 3000;
            } else {
                this.chosen = defaults.slice();
                this.form.dict = "medium";
                this.form.budgetSec = 300;
                this.form.maxCandidates = 6000;
            }
        },

        loadMeta: function () {
            const self = this;
            common.AjaxGet("/api/tool/subdomain/sources", function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "数据源加载失败");
                    return;
                }
                const d = data.data || {};
                self.sources = d.sources || [];
                self.defaults = d.defaults || [];
                if (!self.chosen.length) {
                    self.applyMode(self.form.mode);
                }
            }, function () {
                UI.toast("数据源加载失败，请刷新页面重试");
            });
        },

        start: function () {
            const self = this;
            if (!self.canStart) {
                if (self.authorizeRequired && !self.form.confirmAuthorized) {
                    UI.toast("请先勾选“已获得目标授权”");
                } else {
                    UI.toast("请填写域名并至少选择一个数据源");
                }
                return;
            }

            const payload = {
                target: self.form.target.trim(),
                mode: self.form.mode,
                sources: self.selectedSources,
                dict: self.form.dict,
                dictId: self.form.dictId,
                extraLabels: self.form.extraLabels,
                permute: self.form.permute,
                recursive: self.form.recursive,
                certSan: self.form.certSan,
                takeover: self.form.takeover,
                concurrency: self.form.concurrency,
                timeoutMs: self.form.timeoutMs,
                budgetMs: self.form.budgetSec * 1000,
                maxCandidates: self.form.maxCandidates,
                maxHttpHosts: self.form.maxHttpHosts,
                confirmAuthorized: self.form.confirmAuthorized,
            };

            self.running = true;
            self.stopPoll();
            self.task = null;
            self.selectedHosts = [];
            self.diff = null;
            common.AjaxPost("/api/tool/subdomain/start", payload, function (data) {
                if (data.code !== 0) {
                    self.running = false;
                    UI.toast(data.msg || "启动失败");
                    return;
                }
                const d = data.data || {};
                self.task = {
                    id: d.taskId, root: d.root, mode: d.mode, sources: d.sources,
                    status: "pending", counts: {}, progress: [], notes: [],
                };
                UI.toast(data.msg || "探索已开始");
                self.poll();
            }, function () {
                self.running = false;
                UI.toast("启动失败，请检查登录状态或稍后重试");
            });
        },

        poll: function () {
            const self = this;
            if (!self.task || !self.task.id || !self.running) return;
            self.polling = true;
            common.AjaxGet("/api/tool/subdomain/status/" + encodeURIComponent(self.task.id), function (data) {
                if (data.code !== 0) {
                    self.stopPoll();
                    self.running = false;
                    UI.toast(data.msg || "读取任务状态失败");
                    return;
                }
                self.task = data.data || self.task;
                const status = self.task.status;
                if (status === "done" || status === "error" || status === "canceled") {
                    self.stopPoll();
                    self.running = false;
                    if (status === "done") {
                        UI.toast("探索完成");
                    } else if (status === "canceled") {
                        UI.toast("任务已取消");
                    } else {
                        UI.toast(self.task.error || "探索失败");
                    }
                    self.loadHistory();
                    return;
                }
                self.pollTimer = setTimeout(function () { self.poll(); }, 1200);
            }, function () {
                // 网络抖动时不立刻放弃，2 秒后继续轮询。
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

        cancel: function () {
            const self = this;
            if (!self.task || !self.task.id) return;
            common.AjaxPost("/api/tool/subdomain/cancel/" + encodeURIComponent(self.task.id), {}, function (data) {
                UI.toast(data.msg || (data.code === 0 ? "已取消" : "取消失败"));
                if (data.code === 0) {
                    self.stopPoll();
                    self.running = false;
                    self.loadHistory();
                }
            }, function () {
                UI.toast("取消失败，请稍后重试");
            });
        },

        loadHistory: function () {
            const self = this;
            self.historyLoading = true;
            common.AjaxGet("/api/tool/subdomain/history?limit=12", function (data) {
                self.historyLoading = false;
                if (data.code !== 0) return;
                const d = data.data || {};
                self.history = d.list || [];
            }, function () {
                self.historyLoading = false;
            });
        },

        openHistory: function (id) {
            const self = this;
            if (!id) return;
            self.stopPoll();
            self.selectedHosts = [];
            self.diff = null;
            common.AjaxGet("/api/tool/subdomain/status/" + encodeURIComponent(id), function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取历史失败");
                    return;
                }
                self.task = data.data || null;
                const status = self.task && self.task.status;
                if (status === "pending" || status === "running") {
                    self.running = true;
                    self.poll();
                } else {
                    self.running = false;
                }
            }, function () {
                UI.toast("读取历史失败");
            });
        },

        deleteHistory: function (id) {
            const self = this;
            if (!id) return;
            UI.confirm("删除探索记录", "将删除这条任务与结果，操作不可恢复。", function () {
                common.AjaxPost("/api/tool/subdomain/delete/" + encodeURIComponent(id), {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已删除" : "删除失败"));
                    if (data.code === 0) {
                        if (self.task && self.task.id === id) self.task = null;
                        self.loadHistory();
                    }
                }, function () {
                    UI.toast("删除失败");
                });
            }, true);
        },

        selectVisible: function () {
            const self = this;
            const picked = self.selectedHosts.slice();
            self.filteredHosts.forEach(function (h) {
                if (h.state === "alive" && picked.indexOf(h.host) === -1) picked.push(h.host);
            });
            self.selectedHosts = picked.slice(0, 20);
            if (picked.length > 20) UI.toast("单次最多选择 20 个，已截断");
        },

        toggleVisible: function (ev) {
            const checked = ev && ev.target ? ev.target.checked : false;
            if (checked) {
                this.selectVisible();
                return;
            }
            const alive = this.filteredHosts.filter(function (h) { return h.state === "alive"; }).map(function (h) { return h.host; });
            this.selectedHosts = this.selectedHosts.filter(function (h) { return alive.indexOf(h) === -1; });
        },

        addMonitor: function () {
            const self = this;
            if (!self.task || !self.task.id || !self.selectedHosts.length) return;
            if (self.selectedHosts.length > 20) {
                UI.toast("单次最多加入 20 个，请分批操作");
                return;
            }
            self.addMonitorLoading = true;
            common.AjaxPost("/api/tool/subdomain/add-monitor", {
                taskId: self.task.id,
                hosts: self.selectedHosts,
            }, function (data) {
                self.addMonitorLoading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "加入监测失败");
                    return;
                }
                const d = data.data || {};
                const msg = data.msg || "已处理";
                UI.toast(msg);
                self.selectedHosts = [];
                // 失败列表单独提示，避免只看到总数。
                if (d.failed && d.failed.length) {
                    const first = d.failed[0];
                    setTimeout(function () { UI.toast(first.host + "：" + first.msg); }, 3200);
                }
            }, function () {
                self.addMonitorLoading = false;
                UI.toast("加入监测失败，请稍后重试");
            });
        },

        loadDiff: function () {
            const self = this;
            if (!self.task || !self.task.id) return;
            self.diffLoading = true;
            common.AjaxGet("/api/tool/subdomain/diff?taskId=" + encodeURIComponent(self.task.id), function (data) {
                self.diffLoading = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "没有可对比的历史任务");
                    return;
                }
                self.diff = data.data || null;
            }, function () {
                self.diffLoading = false;
                UI.toast("任务对比失败");
            });
        },

        changeText: function (c) {
            if (!c || !c.fields) return "";
            const self = this;
            const parts = [];
            const before = c.before || {};
            const after = c.after || {};
            c.fields.forEach(function (f) {
                if (f === "state") parts.push("状态 " + self.stateText(before.state) + " → " + self.stateText(after.state));
                else if (f === "httpCode") parts.push("HTTP " + (before.httpCode || "—") + " → " + (after.httpCode || "—"));
                else if (f === "title") parts.push("标题变化");
                else if (f === "wildcard") parts.push("泛解析标记变化");
                else if (f === "confidence") parts.push("置信度 " + (before.confidence || 0) + " → " + (after.confidence || 0));
            });
            return parts.join("，");
        },

        geoText: function (h) {
            if (!h || !h.geo || !h.geo.length) return "";
            return h.geo.map(function (g) {
                return g.address || g.isp || g.ip;
            }).join("；");
        },

        attributionText: function (v) {
            if (v === "high") return "高相关";
            if (v === "medium") return "关联";
            return "低置信";
        },

        attributionClass: function (v) {
            if (v === "high") return "ok";
            if (v === "medium") return "warn";
            return "neutral";
        },

        ignoreOne: function (host) {
            const self = this;
            if (!host) return;
            UI.confirm("忽略子域名", "将从当前结果移除，并让后续同根域扫描自动排除：" + host, function () {
                self.ignoreHosts([host]);
            }, true);
        },

        ignoreSelected: function () {
            const self = this;
            if (!self.selectedHosts.length) return;
            UI.confirm("忽略选中的子域名", "将忽略 " + self.selectedHosts.length + " 个 host，后续同根域扫描自动排除。", function () {
                self.ignoreHosts(self.selectedHosts.slice());
            }, true);
        },

        ignoreHosts: function (hosts) {
            const self = this;
            if (!self.task || !self.task.id || !hosts.length) return;
            common.AjaxPost("/api/tool/subdomain/ignore", {
                root: self.task.root,
                hosts: hosts,
                note: "用户从结果忽略",
            }, function (data) {
                UI.toast(data.msg || (data.code === 0 ? "已忽略" : "忽略失败"));
                if (data.code !== 0) return;
                const drop = hosts;
                self.task.hosts = (self.task.hosts || []).filter(function (h) { return drop.indexOf(h.host) === -1; });
                self.selectedHosts = self.selectedHosts.filter(function (h) { return drop.indexOf(h) === -1; });
                if (self.task.counts) {
                    self.task.counts.unique = Math.max(0, (self.task.counts.unique || 0) - drop.length);
                    self.task.counts.ignored = (self.task.counts.ignored || 0) + drop.length;
                }
            }, function () {
                UI.toast("忽略失败");
            });
        },

        openIgnoreModal: function () {
            this.loadIgnores();
            const el = document.getElementById("subdomainIgnoreModal");
            if (el && typeof bootstrap !== "undefined" && bootstrap.Modal) {
                bootstrap.Modal.getOrCreateInstance(el).show();
            }
        },

        loadIgnores: function () {
            const self = this;
            if (!self.task || !self.task.root) return;
            common.AjaxGet("/api/tool/subdomain/ignores?root=" + encodeURIComponent(self.task.root), function (data) {
                if (data.code !== 0) return;
                const d = data.data || {};
                self.ignores = d.list || [];
            }, function () { });
        },

        unignore: function (host) {
            const self = this;
            if (!self.task || !self.task.root || !host) return;
            common.AjaxPost("/api/tool/subdomain/unignore", { root: self.task.root, hosts: [host] }, function (data) {
                UI.toast(data.msg || (data.code === 0 ? "已移出忽略" : "操作失败"));
                if (data.code === 0) {
                    self.ignores = self.ignores.filter(function (it) { return it.host !== host; });
                }
            }, function () {
                UI.toast("操作失败");
            });
        },

        loadDicts: function () {
            const self = this;
            common.AjaxGet("/api/tool/subdomain/dicts", function (data) {
                if (data.code !== 0) return;
                const d = data.data || {};
                self.dicts = d.list || [];
            }, function () { });
        },

        openDictModal: function () {
            this.loadDicts();
            this.dictForm = { id: "", name: "", content: "" };
            const el = document.getElementById("subdomainDictModal");
            if (el && typeof bootstrap !== "undefined" && bootstrap.Modal) {
                bootstrap.Modal.getOrCreateInstance(el).show();
            }
        },

        editDict: function (id) {
            const self = this;
            if (!id) return;
            common.AjaxGet("/api/tool/subdomain/dicts/" + encodeURIComponent(id), function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取字典失败");
                    return;
                }
                const d = data.data || {};
                self.dictForm = {
                    id: d.id || "",
                    name: d.name || "",
                    content: (d.labels || []).join("\n"),
                };
            }, function () {
                UI.toast("读取字典失败");
            });
        },

        onDictFile: function (ev) {
            const self = this;
            const file = ev && ev.target && ev.target.files ? ev.target.files[0] : null;
            if (!file) return;
            if (file.size > 2 * 1024 * 1024) {
                UI.toast("文件超过 2MB");
                ev.target.value = "";
                return;
            }
            const reader = new FileReader();
            reader.onload = function () {
                self.dictForm.content = String(reader.result || "");
                if (!self.dictForm.name) {
                    self.dictForm.name = file.name.replace(/\.(txt|csv)$/i, "").slice(0, 64);
                }
                UI.toast("已导入文件内容，请检查后保存");
            };
            reader.onerror = function () { UI.toast("读取文件失败"); };
            reader.readAsText(file);
        },

        saveDict: function () {
            const self = this;
            if (!self.dictForm.name || !self.dictForm.name.trim()) {
                UI.toast("请填写字典名称");
                return;
            }
            if (!self.dictForm.content || !self.dictForm.content.trim()) {
                UI.toast("请填写字典内容");
                return;
            }
            self.dictBusy = true;
            common.AjaxPost("/api/tool/subdomain/dict/save", {
                id: self.dictForm.id,
                name: self.dictForm.name.trim(),
                content: self.dictForm.content,
            }, function (data) {
                self.dictBusy = false;
                UI.toast(data.msg || (data.code === 0 ? "已保存" : "保存失败"));
                if (data.code === 0) {
                    const d = data.data || {};
                    self.dictForm.id = d.id || self.dictForm.id;
                    self.loadDicts();
                }
            }, function () {
                self.dictBusy = false;
                UI.toast("保存字典失败");
            });
        },

        deleteDict: function (id) {
            const self = this;
            if (!id) return;
            UI.confirm("删除自定义字典", "删除后已保存的标签不可恢复，但不会影响已经完成的任务。", function () {
                common.AjaxPost("/api/tool/subdomain/dict/delete/" + encodeURIComponent(id), {}, function (data) {
                    UI.toast(data.msg || (data.code === 0 ? "已删除" : "删除失败"));
                    if (data.code === 0) {
                        if (self.dictForm.id === id) self.dictForm = { id: "", name: "", content: "" };
                        if (self.form.dictId === id) self.form.dictId = "";
                        self.loadDicts();
                    }
                }, function () {
                    UI.toast("删除字典失败");
                });
            }, true);
        },

        exportFile: function (format) {
            if (!this.task || !this.task.id) return;
            window.location.href = "/api/tool/subdomain/export?taskId=" + encodeURIComponent(this.task.id) + "&format=" + format;
        },

        copyHost: function (host) {
            UI.copy(host);
        },

        sourceLabel: function (key) {
            for (let i = 0; i < this.sources.length; i++) {
                if (this.sources[i].key === key) return this.sources[i].label;
            }
            const fallback = {
                certspotter: "CertSpotter", crt: "crt.sh", hackertarget: "HackerTarget",
                wayback: "Wayback", commoncrawl: "Common Crawl", dict: "字典", crawl: "爬虫",
                records: "邮件/SRV", "site-data": "平台数据", "cert-san": "证书 SAN", recursive: "递归",
                takeover: "接管检测",
            };
            return fallback[key] || key;
        },

        countOf: function (state) {
            if (!this.task || !this.task.hosts) return 0;
            return this.task.hosts.filter(function (h) { return h.state === state; }).length;
        },

        stateText: function (state) {
            if (state === "alive") return "存活";
            if (state === "dns-only") return "仅 DNS";
            if (state === "dead") return "不可解析";
            return state || "—";
        },

        stateClass: function (state) {
            if (state === "alive") return "ok";
            if (state === "dns-only") return "warn";
            if (state === "dead") return "neutral";
            return "neutral";
        },

        httpClass: function (code) {
            if (!code) return "neutral";
            if (code >= 500) return "danger";
            if (code >= 400) return "warn";
            if (code >= 200) return "ok";
            return "neutral";
        },

        confidenceClass: function (v) {
            if (v >= 80) return "ok-text";
            if (v >= 60) return "warn-text";
            return "muted";
        },

        progressText: function (status) {
            switch (status) {
                case "running": return "执行中";
                case "done": return "完成";
                case "error": return "失败";
                case "skipped": return "跳过";
                default: return "等待";
            }
        },

        progressClass: function (status) {
            switch (status) {
                case "done": return "ok";
                case "error": return "danger";
                case "running": return "info";
                default: return "neutral";
            }
        },

        historyStatusText: function (status) {
            switch (status) {
                case "done": return "完成";
                case "running": return "运行中";
                case "pending": return "等待";
                case "error": return "失败";
                case "canceled": return "已取消";
                default: return status || "—";
            }
        },

        historyStatusClass: function (status) {
            switch (status) {
                case "done": return "ok";
                case "running": return "info";
                case "pending": return "neutral";
                case "error": return "danger";
                case "canceled": return "warn";
                default: return "neutral";
            }
        },
    },
});

app.mount("#app");
