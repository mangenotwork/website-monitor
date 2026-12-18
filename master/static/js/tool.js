const { createApp } = Vue;
const common = new Utils;

// toolDNSStatus 统一 DNS 服务器状态：后端返回 status，兼容旧数据按 ips 推断。
function toolDNSStatus(d) {
    if (!d) return "error";
    if (d.status) return d.status;
    return (d.ips && d.ips.length) ? "ok" : "error";
}

// ipLocRows / ipLocMap：把配置里的 map 与页面表格行互转。
function ipLocRows(map) {
    const rows = [];
    if (map) {
        Object.keys(map).forEach(function (k) { rows.push({ k: k, v: map[k] }); });
    }
    return rows;
}

function ipLocMap(rows) {
    const out = {};
    (rows || []).forEach(function (row) {
        const key = (row.k || "").trim();
        if (key) out[key] = row.v == null ? "" : String(row.v);
    });
    return out;
}

function ipLocDefaultForm() {
    return {
        provider: "offline",
        urlTemplate: "",
        method: "GET",
        keyField: "key",
        key: "",
        headerRows: [],
        queryRows: [],
        bodyTemplate: "",
        contentType: "application/json",
        addressPath: "",
        countryPath: "",
        provincePath: "",
        cityPath: "",
        ispPath: "",
        timeoutMs: 5000,
    };
}

const TOOLS = [
    { id: 1, group: "站点分析", name: "TDK 与图标", slug: "tdk", icon: "layers", key: "url", placeholder: "https://www.example.com", desc: "获取网页的 Title、Description、Keywords 与 favicon" },
    { id: 8, group: "站点分析", name: "站点信息", slug: "site-info", icon: "globe", key: "host", placeholder: "www.example.com", desc: "采集标题、DNS、IP 属地、证书、备案与 Whois" },
    { id: 2, group: "网络", name: "IP 属地", slug: "ip", icon: "zap", key: "ip", placeholder: "223.5.5.5 或 https://example.com", desc: "查询 IP 或域名的地理位置与运营商（支持带 http/https 的完整地址）" },
    { id: 3, group: "网络", name: "DNS 查询", slug: "dns", icon: "server", key: "host", placeholder: "www.example.com", desc: "使用本地与公共 DNS 解析域名，对比解析结果与耗时" },
    { id: 6, group: "网络", name: "在线 Ping", slug: "ping", icon: "activity", key: "ip", placeholder: "223.5.5.5 或 https://example.com", desc: "连续发起 4 次 ICMP 探测（支持 IP、域名与完整 URL）" },
    { id: 9, group: "网络", name: "端口扫描", slug: "portscan", icon: "server", key: "host", placeholder: "example.com、10.0.0.8 或完整 URL", desc: "TCP/UDP 端口扫描（connect 探测），支持指定在线探针从该节点的网络发起" },
    { id: 10, group: "网络", name: "MAC 地址扫描", slug: "macscan", icon: "activity", key: "target", placeholder: "192.168.1.0/24 或 192.168.1.10", desc: "扫描执行节点所在局域网，读取 ARP/邻居表得到 IP → MAC；支持指定在线探针" },
    { id: 11, group: "网络", name: "半开扫描（SYN）", slug: "syn", icon: "shield", key: "host", placeholder: "example.com、10.0.0.8 或完整 URL", desc: "TCP SYN 半开扫描：不完成握手，按 SYN-ACK/RST 判断端口状态；需要 Linux 执行节点与 root/CAP_NET_RAW" },
    { id: 12, group: "网络", name: "ICMP 扫描", slug: "icmp", icon: "activity", key: "target", placeholder: "192.168.1.0/24、10.0.0.1-10.0.0.20 或域名", desc: "ICMP Echo 批量探测：对 CIDR/区间/域名列表逐个 Ping，给出存活、丢包与 RTT；需要原始套接字权限" },
    { id: 13, group: "网络", name: "WWW 服务扫描", slug: "wwwscan", icon: "globe", key: "host", placeholder: "example.com 或 10.0.0.8", desc: "在常见 Web 端口上识别 HTTP/HTTPS 服务指纹：状态码、Server、框架、标题、TLS 与证书；支持指定在线探针" },
    { id: 15, group: "网络", name: "Nmap 深度扫描", slug: "nmap", icon: "shield", key: "target", placeholder: "example.com、10.0.0.8 或 CIDR", desc: "服务版本识别、操作系统指纹与 NSE 脚本；本机或指定探针执行，独立页面" },
    { id: 4, group: "域名与证书", name: "Whois", slug: "whois", icon: "search", key: "host", placeholder: "example.com", desc: "查询域名注册信息与 IANA 根服务器响应" },
    { id: 5, group: "域名与证书", name: "ICP备案号提取", slug: "icp", icon: "book", key: "host", placeholder: "example.com", desc: "抓取网站页面并从页脚提取 ICP 备案号，同时提取公司信息与联系方式" },
    { id: 7, group: "域名与证书", name: "SSL 证书", slug: "ssl", icon: "shield", key: "url", placeholder: "https://www.example.com", desc: "获取证书有效期、颁发者、算法与备用域名" },
    { id: 14, group: "域名与证书", name: "子域名探索", slug: "subdomain", icon: "search", key: "host", placeholder: "example.com", desc: "证书透明度、字典枚举、网页爬虫、归档与邮件/SRV 多源汇总；独立页面，结果可导出" },
];

// toolIdFromSlug 把 /tool/<slug> 的 slug 换成工具 ID。
// 侧栏每个工具是独立 URL，页面不再有内部工具列表，slug 是唯一入口。
function toolIdFromSlug(slug) {
    const hit = TOOLS.filter(function (t) { return t.slug === (slug || "").trim(); })[0];
    return hit ? hit.id : 1;
}

const API = {    1: function (v) { return "/api/tool/website/tdki?url=" + encodeURIComponent(v); },
    2: function (v) { return "/api/tool/ip?ip=" + encodeURIComponent(v); },
    3: function (v) { return "/api/tool/nsLookUp/all?host=" + encodeURIComponent(v); },
    4: function (v) { return "/api/tool/whois?host=" + encodeURIComponent(v); },
    5: function (v, deep) { return "/api/tool/icp?host=" + encodeURIComponent(v) + (deep ? "&deep=1" : ""); },
    6: function (v) { return "/api/tool/ping?ip=" + encodeURIComponent(v); },
    7: function (v) { return "/api/tool/certificate?url=" + encodeURIComponent(v); },
    8: function (v) { return "/api/tool/website/collectInfo?host=" + encodeURIComponent(v); },
};

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            tools: TOOLS,
            // active 由当前 URL（/tool/<slug>）决定；未知 slug 落到 TDK
            active: toolIdFromSlug(window.__WM_TOOL__),
            params: { 1: "", 2: "", 3: "", 4: "", 5: "", 6: "", 7: "", 8: "", 9: "", 10: "", 11: "", 12: "", 13: "" },
            icpDeep: false,
            result: {},
            loading: false,
            error: "",
            historyList: [],

            // 端口扫描
            monitors: [],
            scanTimer: null,
            scan: {
                protocol: "tcp",
                ports: "21,22,23,25,53,80,110,143,443,445,3306,3389,5432,6379,8080,8443",
                timeoutMs: 1000,
                concurrency: 20,
                monitor: "",
                nodeMode: "single",
                monitors: [],
                monitorNames: [],
                nodes: [],
                doneNodes: 0,
                totalNodes: 0,
                openOnly: false,
                taskId: "",
                mode: "",
                monitorName: "",
                status: "",
                warning: "",
            },

            // MAC 地址扫描
            macScanTimer: null,
            mac: {
                timeoutMs: 500,
                concurrency: 64,
                monitor: "",
                taskId: "",
                mode: "",
                monitorName: "",
                status: "",
            },

            // ICMP 扫描
            icmp: {
                timeoutMs: 1000,
                count: 3,
                concurrency: 32,
                monitor: "",
                aliveOnly: false,
                taskId: "",
                mode: "",
                monitorName: "",
                status: "",
                warning: "",
                note: "",
            },

            // WWW 服务扫描
            www: {
                ports: "80,443,8080,8443,8000,8888,3000,9000",
                path: "/",
                timeoutMs: 3000,
                concurrency: 16,
                followRedirect: false,
                monitor: "",
                openOnly: true,
                taskId: "",
                mode: "",
                monitorName: "",
                status: "",
                warning: "",
            },

            // IP 属地来源设置
            ipLocModal: null,
            ipLocMeta: { offline: { version: "2026.12", note: "" } },
            ipLocProviders: [
                { value: "offline", label: "内置离线库（默认，数据 2026.12）" },
                { value: "aliyun", label: "阿里云 IP 属地接口" },
                { value: "tencent", label: "腾讯云 IP 属地接口" },
                { value: "baidu", label: "百度云 IP 属地接口" },
                { value: "custom", label: "自定义 HTTP 接口" },
            ],
            ipLocForm: ipLocDefaultForm(),
            ipLocTestIp: "8.8.8.8",
            ipLocTesting: false,
            ipLocSaving: false,
            ipLocTestResult: null,
            ipLocTestRaw: "",
        }
    },

    computed: {
        current() {
            return this.tools.find(function (t) { return t.id === this.active; }, this) || this.tools[0];
        },
        dnsSummary() {
            const r = this.result[3] || {};
            const list = r.list || [];
            const counts = { ok: 0, timeout: 0, error: 0 };
            list.forEach(function (d) {
                const s = toolDNSStatus(d);
                if (s === "ok") counts.ok++;
                else if (s === "timeout") counts.timeout++;
                else counts.error++;
            });
            return counts;
        },

        onlineMonitors() {
            // 内置探针与 master 本机是同一台机器，排除它避免执行节点重复/命名口径不一致
            return (this.monitors || []).filter(function (m) {
                const name = (m.name || "").trim().toLowerCase();
                return m.online && name !== "builtin" && name !== "内置探针";
            });
        },

        scanExecutorText() {
            if (this.scan.mode === "multi") {
                const total = this.scan.totalNodes || this.scan.monitorNames.length;
                const done = this.scan.doneNodes || 0;
                return total ? ("多探针并发（" + done + "/" + total + " 完成）") : "多探针并发";
            }
            if (this.scan.mode === "remote") return this.scan.monitorName || "指定探针";
            if (this.scan.mode === "master") return "master 本机";
            return "";
        },

        // 多探针扫描中失败的节点，结果面板里单独提示
        scanNodeErrors() {
            return (this.scan.nodes || []).filter(function (n) { return n && n.error; });
        },

        scanNodeErrorText() {
            return this.scanNodeErrors.map(function (n) { return n.monitor; }).join("、");
        },

        macExecutorText() {
            if (this.mac.mode === "remote") return this.mac.monitorName || "指定探针";
            if (this.mac.mode === "master") return "master 本机";
            return "";
        },

        // 端口扫描结果（端口扫描 9 与 SYN 半开 11 共用同一套结果结构）
        portResult() {
            return this.result[this.active] || null;
        },

        // 端口结果：默认按端口升序；勾选「仅看开放」时只保留 open / open|filtered
        scanPorts() {
            const r = this.portResult;
            if (!r || !Array.isArray(r.ports)) return [];
            if (!this.scan.openOnly) return r.ports;
            return r.ports.filter(function (p) {
                return p.state === "open" || p.state === "open|filtered";
            });
        },

        actionText() {
            if (this.loading) {
                if (this.isScanTool) return "扫描中…";
                return "查询中…";
            }
            if (this.isScanTool) return "开始扫描";
            return "查询";
        },

        // 端口扫描 / SYN 半开 / MAC 扫描都属于“扫描”，文案不再用“查询”
        isScanTool() {
            return this.active === 9 || this.active === 10 || this.active === 11 || this.active === 12 || this.active === 13;
        },

        // 模板里不能直接调用方法，这里给一个同名布尔值
        isScanToolBool() {
            return this.isScanTool;
        },

        resultMetaText() {
            return this.isScanTool ? "扫描完成" : "查询完成";
        },

        resultErrorTitle() {
            return this.isScanTool ? "扫描失败" : "查询失败";
        },

        historyTitle() {
            return this.isScanTool ? "最近扫描" : "最近查询";
        },

        /* ---------------- ICMP 扫描结果 ---------------- */

        // icmpHosts 结果列表：默认显示全部，勾选「仅看存活」后只留存活。
        // 注意：模板里是 `v-for="h in icmpHosts"` / `icmpHosts.length`，
        // 必须放在 computed 里（放 methods 会拿到函数本身，长度恒为 0，表格永远不显示）。
        icmpHosts: function () {
            const r = this.result[12];
            if (!r || !Array.isArray(r.hosts)) return [];
            if (this.icmp.aliveOnly) {
                return r.hosts.filter(function (h) { return h.alive; });
            }
            return r.hosts;
        },

        icmpSummary: function () {
            const r = this.result[12];
            if (!r) return "";
            const parts = ["存活 " + (r.alive || 0), "不可达 " + (r.dead || 0)];
            if (r.errorCount) parts.push("错误 " + r.errorCount);
            return parts.join(" · ");
        },

        // icmpAllFailedReason 整批都探测不到时给出的原因（通常是权限/路由问题）
        icmpAllFailedReason: function () {
            const r = this.result[12];
            if (!r) return "";
            if (r.error) return r.error;
            if ((r.alive || 0) === 0 && (r.total || 0) > 0) {
                return "所有目标都没有回包：可能被防火墙拦截 ICMP，或该网段确实没有在线主机";
            }
            return "";
        },

        /* ---------------- WWW 服务扫描结果 ---------------- */

        // wwwServices 结果列表：模板按计算属性使用（v-for / .length），同样必须在 computed 里
        wwwServices: function () {
            const r = this.result[13];
            if (!r || !Array.isArray(r.services)) return [];
            if (this.www.openOnly) {
                return r.services.filter(function (s) { return !s.closed; });
            }
            return r.services;
        },

        wwwSummary: function () {
            const r = this.result[13];
            if (!r) return "";
            const parts = ["Web 服务 " + (r.open || 0), "未开放 " + (r.closed || 0)];
            if (r.errorCount) parts.push("异常 " + r.errorCount);
            return parts.join(" · ");
        },
    },

    created: function () {
        this.mail.getInfo();
        this.loadHistory(this.active);
        this.loadIPLocMeta();
        this.loadMonitors();
    },

    unmounted: function () {
        if (this.scanTimer) clearTimeout(this.scanTimer);
        if (this.macScanTimer) clearTimeout(this.macScanTimer);
    },

    mounted: function () {
        const el = document.getElementById("ipLocModal");
        if (el && window.bootstrap) this.ipLocModal = new bootstrap.Modal(el);

        // 右上角菜单「IP 属地设置」跳转过来时（/tool?ipset=1）直接选中 IP 工具并打开设置弹窗
        const params = new URLSearchParams(location.search);
        if (params.get("ipset") === "1") {
            this.active = 2;
            this.loadHistory(2);
            if (this.ipLocModal) this.openIPLocModal();
        }
    },

    methods: {
        select: function (id) {
            this.active = id;
            this.error = "";
            this.loading = false;
            if (this.scanTimer) { clearTimeout(this.scanTimer); this.scanTimer = null; }
            if (this.macScanTimer) { clearTimeout(this.macScanTimer); this.macScanTimer = null; }
            if (id === 9 || id === 10 || id === 11) this.loadMonitors();
            this.loadHistory(id);
        },

        submit: function () {
            const self = this;
            const id = this.active;
            const value = (this.params[id] || "").trim();
            if (!value) { UI.toast(this.isScanTool ? "请输入目标" : "请输入查询内容"); return; }
            if (this.loading) return;

            if (id === 9) { this.startPortScan(value); return; }
            if (id === 11) { this.startPortScan(value, "syn"); return; }
            if (id === 10) { this.startMacScan(value); return; }
            if (id === 12) { this.startIcmpScan(value); return; }
            if (id === 13) { this.startWwwScan(value); return; }

            this.loading = true;
            this.error = "";
            common.AjaxGet(API[id](value, this.icpDeep), function (data) {
                self.loading = false;
                if (data.code !== 0) {
                    self.error = data.msg || "查询失败";
                    return;
                }
                self.result[id] = data.data;
                self.setHistory(id, value);
            });
        },

        hasResult: function () {
            const r = this.result[this.active];
            return r !== undefined && r !== null && r !== "";
        },

        icpTypeClass: function (type) {
            if (!type) return "neutral";
            if (type.indexOf("许可") !== -1) return "warn";
            if (type.indexOf("公安") !== -1) return "info";
            return "ok";
        },

        icpScopeLabel: function (scope) {
            const map = {
                "beian-link": "备案链接",
                footer: "页脚区域",
                "page-tail": "页面尾部",
                body: "全文",
                deep: "栏目页",
            };
            return map[scope] || scope || "—";
        },

        pageStatusClass: function (p) {
            if (!p || !p.ok) return "danger";
            if (p.icp) return "ok";
            return "neutral";
        },

        setHistory: function (id, value) {
            const self = this;
            common.AjaxPost("/api/tool/history?toolID=" + id + "&value=" + encodeURIComponent(value), "", function () {
                self.loadHistory(id);
            });
        },

        loadHistory: function (id) {
            const self = this;
            common.AjaxGet("/api/tool/history?toolID=" + id, function (data) {
                if (data.code === 0) self.historyList = data.data || [];
            });
        },

        pick: function (value) {
            this.params[this.active] = value;
            this.submit();
        },

        clearHistory: function () {
            const self = this;
            UI.confirm("清空工具历史", "将清空该工具的最近记录，且不可恢复。确定继续？", function () {
                common.AjaxPost("/api/tool/history/clear?toolID=" + self.active, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    self.historyList = [];
                    UI.toast("已清空历史");
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        /* ---------------- 端口扫描 ---------------- */

        loadMonitors: function () {
            const self = this;
            common.AjaxGet("/api/monitor/list", function (data) {
                if (data.code === 0) self.monitors = data.data || [];
            });
        },

        usePortPreset: function (kind) {
            if (kind === "web") this.scan.ports = "80,443,8000,8080,8443";
            else if (kind === "db") this.scan.ports = "1433,1521,3306,5432,6379,11211,27017";
            else this.scan.ports = "21,22,23,25,53,80,110,143,443,445,3306,3389,5432,6379,8080,8443";
        },

        startPortScan: function (host, protocolOverride) {
            const self = this;
            const s = this.scan;
            const key = this.active;
            if (!(s.ports || "").trim()) { UI.toast("请填写端口列表"); return; }
            const timeout = Number(s.timeoutMs);
            if (!(timeout >= 200 && timeout <= 5000)) { UI.toast("单端口超时需在 200-5000ms 之间"); return; }
            const conc = Number(s.concurrency);
            if (!(conc >= 1 && conc <= 100)) { UI.toast("并发需在 1-100 之间"); return; }

            this.loading = true;
            this.error = "";
            this.result[key] = null;
            s.taskId = "";
            s.status = "pending";
            s.mode = "";
            s.monitorName = "";
            s.warning = "";
            s.nodes = [];
            s.doneNodes = 0;
            s.totalNodes = 0;

            const multi = s.nodeMode === "multi";
            if (multi && (s.monitors || []).length < 2) {
                this.loading = false;
                UI.toast("多探针并发请至少选择 2 个探针");
                return;
            }
            s.monitorNames = multi ? (s.monitors || []).slice() : [];

            const payload = {
                host: host,
                protocol: protocolOverride || s.protocol,
                ports: (s.ports || "").trim(),
                timeoutMs: timeout,
                concurrency: conc,
                monitor: multi ? "" : (s.monitor || ""),
                monitors: multi ? (s.monitors || []) : [],
            };

            common.AjaxPost("/api/tool/portscan/start", payload, function (data) {
                if (data.code !== 0) {
                    self.loading = false;
                    self.error = data.msg || "启动扫描失败";
                    return;
                }
                const out = data.data || {};
                s.taskId = out.taskId || "";
                s.mode = out.mode || "";
                s.monitorName = out.monitor || "";
                s.status = out.status || "pending";
                s.warning = out.warning || "";
                if (out.monitors && out.monitors.length) {
                    s.monitorNames = out.monitors.slice();
                    s.totalNodes = out.monitors.length;
                }
                if (s.warning) UI.toast(s.warning);
                self.setHistory(key, host);
                self.pollPortScan(s.taskId, key);
            }, function () {
                self.loading = false;
                self.error = "启动扫描失败，请检查网络后重试";
            });
        },

        pollPortScan: function (taskId, key) {
            const self = this;
            if (!taskId) { this.loading = false; return; }
            if (this.scanTimer) clearTimeout(this.scanTimer);
            this.scanTimer = setTimeout(function () {
                common.AjaxGet("/api/tool/portscan/status/" + encodeURIComponent(taskId), function (data) {
                    if (data.code !== 0) {
                        self.loading = false;
                        self.error = data.msg || "读取扫描状态失败";
                        return;
                    }
                    const st = data.data || {};
                    self.scan.status = st.status || "";
                    self.scan.mode = st.mode || self.scan.mode;
                    self.scan.monitorName = st.monitor || self.scan.monitorName;
                    if (st.nodes) {
                        self.scan.nodes = st.nodes;
                        self.scan.doneNodes = st.doneNodes || 0;
                        self.scan.totalNodes = st.totalNodes || self.scan.monitorNames.length;
                        self.scan.mode = "multi";
                    }
                    if (st.status === "done") {
                        self.loading = false;
                        self.result[key] = st.result || null;
                        return;
                    }
                    if (st.status === "error") {
                        self.loading = false;
                        self.error = st.error || "扫描失败";
                        return;
                    }
                    self.pollPortScan(taskId, key);
                }, function () {
                    self.loading = false;
                    self.error = "读取扫描状态失败";
                });
            }, 700);
        },

        scanProtocolLabel: function (p) {
            if (p === "syn") return "TCP SYN（半开）";
            return (p || "tcp").toUpperCase();
        },

        /* ---------------- ICMP 扫描 ---------------- */

        startIcmpScan: function (target) {
            const self = this;
            const ic = this.icmp;

            const count = Number(ic.count);
            if (!(count >= 1 && count <= 10)) { UI.toast("探测次数需在 1-10 之间"); return; }
            const timeout = Number(ic.timeoutMs);
            if (!(timeout >= 200 && timeout <= 5000)) { UI.toast("单目标超时需在 200-5000ms 之间"); return; }
            const conc = Number(ic.concurrency);
            if (!(conc >= 1 && conc <= 256)) { UI.toast("并发需在 1-256 之间"); return; }

            this.loading = true;
            this.error = "";
            this.result[12] = null;
            this.icmp.status = "";
            this.icmp.warning = "";
            this.icmp.note = "";
            this.icmp.mode = ic.monitor ? "remote" : "master";
            this.icmp.monitorName = ic.monitor || "";

            common.AjaxPost("/api/tool/icmp/start", {
                target: target,
                timeoutMs: timeout,
                count: count,
                concurrency: conc,
                monitor: ic.monitor || "",
            }, function (data) {
                if (data.code !== 0) {
                    self.loading = false;
                    self.error = data.msg || "启动失败";
                    return;
                }
                const d = data.data || {};
                self.icmp.taskId = d.taskId || "";
                self.icmp.mode = d.mode || self.icmp.mode;
                self.icmp.monitorName = d.monitor || "";
                self.icmp.warning = d.warning || "";
                self.icmp.note = d.note || "";
                self.setHistory(12, target);
                if (d.warning) UI.toast(d.warning);
                self.pollIcmpScan(self.icmp.taskId);
            }, function () {
                self.loading = false;
                self.error = "启动失败，请稍后重试";
            });
        },

        pollIcmpScan: function (taskId) {
            const self = this;
            if (!taskId) { this.loading = false; return; }
            if (this.scanTimer) clearTimeout(this.scanTimer);
            this.scanTimer = setTimeout(function () {
                common.AjaxGet("/api/tool/icmp/status/" + encodeURIComponent(taskId), function (data) {
                    if (data.code !== 0) {
                        self.loading = false;
                        self.error = data.msg || "读取扫描状态失败";
                        return;
                    }
                    const st = data.data || {};
                    self.icmp.status = st.status || "";
                    self.icmp.mode = st.mode || self.icmp.mode;
                    self.icmp.monitorName = st.monitor || self.icmp.monitorName;
                    if (st.status === "done") {
                        self.loading = false;
                        self.result[12] = st.result || null;
                        return;
                    }
                    if (st.status === "error") {
                        self.loading = false;
                        self.error = st.error || "扫描失败";
                        return;
                    }
                    self.pollIcmpScan(taskId);
                }, function () {
                    self.loading = false;
                    self.error = "读取扫描状态失败";
                });
            }, 800);
        },

        // rttText 显示 RTT：局域网常出现亚毫秒，取整会变成 0ms，看起来像没测到
        rttText: function (ms, recv) {
            if (!recv) return '—';
            const n = Number(ms) || 0;
            if (n < 1) return '<1ms';
            return n + 'ms';
        },

        /* ---------------- WWW 服务扫描 ---------------- */

        startWwwScan: function (host) {
            const self = this;
            const w = this.www;

            const timeout = Number(w.timeoutMs);
            if (!(timeout >= 500 && timeout <= 15000)) { UI.toast("单端口超时需在 500-15000ms 之间"); return; }
            const conc = Number(w.concurrency);
            if (!(conc >= 1 && conc <= 64)) { UI.toast("并发需在 1-64 之间"); return; }

            this.loading = true;
            this.error = "";
            this.result[13] = null;
            this.www.status = "";
            this.www.warning = "";
            this.www.mode = w.monitor ? "remote" : "master";
            this.www.monitorName = w.monitor || "";

            common.AjaxPost("/api/tool/wwwscan/start", {
                host: host,
                ports: (w.ports || "").trim(),
                path: (w.path || "").trim(),
                timeoutMs: timeout,
                concurrency: conc,
                followRedirect: !!w.followRedirect,
                monitor: w.monitor || "",
            }, function (data) {
                if (data.code !== 0) {
                    self.loading = false;
                    self.error = data.msg || "启动失败";
                    return;
                }
                const d = data.data || {};
                self.www.taskId = d.taskId || "";
                self.www.mode = d.mode || self.www.mode;
                self.www.monitorName = d.monitor || "";
                self.www.warning = d.warning || "";
                self.setHistory(13, host);
                if (d.warning) UI.toast(d.warning);
                self.pollWwwScan(self.www.taskId);
            }, function () {
                self.loading = false;
                self.error = "启动失败，请稍后重试";
            });
        },

        pollWwwScan: function (taskId) {
            const self = this;
            if (!taskId) { this.loading = false; return; }
            if (this.scanTimer) clearTimeout(this.scanTimer);
            this.scanTimer = setTimeout(function () {
                common.AjaxGet("/api/tool/wwwscan/status/" + encodeURIComponent(taskId), function (data) {
                    if (data.code !== 0) {
                        self.loading = false;
                        self.error = data.msg || "读取扫描状态失败";
                        return;
                    }
                    const st = data.data || {};
                    self.www.status = st.status || "";
                    self.www.mode = st.mode || self.www.mode;
                    self.www.monitorName = st.monitor || self.www.monitorName;
                    if (st.status === "done") {
                        self.loading = false;
                        self.result[13] = st.result || null;
                        return;
                    }
                    if (st.status === "error") {
                        self.loading = false;
                        self.error = st.error || "扫描失败";
                        return;
                    }
                    self.pollWwwScan(taskId);
                }, function () {
                    self.loading = false;
                    self.error = "读取扫描状态失败";
                });
            }, 800);
        },

        wwwCodeClass: function (code) {
            if (!code) return "neutral";
            if (code >= 200 && code < 300) return "ok";
            if (code >= 300 && code < 400) return "info";
            if (code >= 400 && code < 500) return "warn";
            if (code >= 500) return "danger";
            return "neutral";
        },

        scanStateLabel: function (state) {
            const map = { open: "开放", closed: "关闭", filtered: "过滤/超时", "open|filtered": "开放/过滤", error: "错误" };
            return map[state] || state || "—";
        },

        scanStateClass: function (state) {
            if (state === "open") return "ok";
            if (state === "closed") return "neutral";
            if (state === "error") return "danger";
            return "warn";
        },

        copyText: function (text) { UI.copy(text); },

        /* ---------------- MAC 地址扫描 ---------------- */

        startMacScan: function (target) {
            const self = this;
            const m = this.mac;
            const timeout = Number(m.timeoutMs);
            if (!(timeout >= 100 && timeout <= 3000)) { UI.toast("单地址超时需在 100-3000ms 之间"); return; }
            const conc = Number(m.concurrency);
            if (!(conc >= 1 && conc <= 128)) { UI.toast("并发需在 1-128 之间"); return; }

            this.loading = true;
            this.error = "";
            this.result[10] = null;
            m.taskId = "";
            m.status = "pending";
            m.mode = "";
            m.monitorName = "";

            common.AjaxPost("/api/tool/macscan/start", {
                target: target,
                timeoutMs: timeout,
                concurrency: conc,
                monitor: m.monitor || "",
            }, function (data) {
                if (data.code !== 0) {
                    self.loading = false;
                    self.error = data.msg || "启动扫描失败";
                    return;
                }
                const out = data.data || {};
                m.taskId = out.taskId || "";
                m.mode = out.mode || "";
                m.monitorName = out.monitor || "";
                m.status = out.status || "pending";
                self.setHistory(10, target);
                self.pollMacScan(m.taskId);
            }, function () {
                self.loading = false;
                self.error = "启动扫描失败，请检查网络后重试";
            });
        },

        pollMacScan: function (taskId) {
            const self = this;
            if (!taskId) { this.loading = false; return; }
            if (this.macScanTimer) clearTimeout(this.macScanTimer);
            this.macScanTimer = setTimeout(function () {
                common.AjaxGet("/api/tool/macscan/status/" + encodeURIComponent(taskId), function (data) {
                    if (data.code !== 0) {
                        self.loading = false;
                        self.error = data.msg || "读取扫描状态失败";
                        return;
                    }
                    const st = data.data || {};
                    self.mac.status = st.status || "";
                    self.mac.mode = st.mode || self.mac.mode;
                    self.mac.monitorName = st.monitor || self.mac.monitorName;
                    if (st.status === "done") {
                        self.loading = false;
                        self.result[10] = st.result || null;
                        return;
                    }
                    if (st.status === "error") {
                        self.loading = false;
                        self.error = st.error || "扫描失败";
                        return;
                    }
                    self.pollMacScan(taskId);
                }, function () {
                    self.loading = false;
                    self.error = "读取扫描状态失败";
                });
            }, 700);
        },

        ipText: function (d) {
            if (!d) return "—";
            if (d.ips && d.ips.length) return d.ips.join(", ");
            return "—";
        },

        aaaaText: function (d) {
            if (!d || !d.aaaa || !d.aaaa.length) return "—";
            return d.aaaa.join(", ");
        },

        ms: function (v) {
            return Math.round(Number(v) || 0);
        },

        // pingOkCount 统计 4 次 ICMP 探测里可达的次数
        pingOkCount: function (r) {
            const list = (r && r.list) || [];
            let ok = 0;
            list.forEach(function (p) { if (!p.err) ok++; });
            return ok;
        },

        maxDnsMs: function (list) {
            const arr = list || [];
            let max = 0;
            arr.forEach(function (d) {
                const v = Number(d && d.ms) || 0;
                if (v > max) max = v;
            });
            return max;
        },

        dnsStatusLabel: function (d) {
            const s = toolDNSStatus(d);
            if (s === "ok") return "可用";
            if (s === "timeout") return "超时";
            return "失败";
        },

        dnsStatusClass: function (d) {
            const s = toolDNSStatus(d);
            if (s === "ok") return "ok";
            if (s === "timeout") return "warn";
            return "danger";
        },

        checkDNSServers: function () {
            const self = this;
            if (this.loading) return;
            this.loading = true;
            common.AjaxGet("/api/tool/dns/check", function (data) {
                self.loading = false;
                if (data.code !== 0) {
                    self.error = data.msg || "检测失败";
                    return;
                }
                self.result[3] = { list: (data.data || []).slice(), ips: [], checkMode: true };
                UI.toast("已检测 " + (data.data || []).length + " 个 DNS 服务器");
            }, function () {
                self.loading = false;
                UI.toast("检测失败");
            });
        },

        /* ---------------- IP 属地来源设置 ---------------- */

        sourceLabel: function (r) {
            if (!r) return "—";
            const map = {
                offline: "内置离线库",
                "offline-fallback": "内置离线库（在线接口失败回退）",
                aliyun: "阿里云接口",
                tencent: "腾讯云接口",
                baidu: "百度云接口",
                custom: "自定义接口",
                cache: "本地缓存",
            };
            return map[r.source] || (r.source || "—");
        },

        openIPLocModal: function () {
            const self = this;
            if (this.ipLocModal) this.ipLocModal.show();
            common.AjaxGet("/api/iploc/conf", function (data) {
                if (data.code !== 0) {
                    UI.toast(data.msg || "读取 IP 属地配置失败");
                    return;
                }
                self.ipLocForm = self.ipLocFormFrom(data.data);
                self.ipLocTestResult = null;
                self.ipLocTestRaw = "";
            });
            this.loadIPLocMeta();
        },

        ipLocFormFrom: function (cfg) {
            const c = cfg || {};
            return {
                provider: c.provider || "offline",
                urlTemplate: c.urlTemplate || "",
                method: c.method || "GET",
                keyField: c.keyField || "key",
                key: c.key || "",
                headerRows: ipLocRows(c.header),
                queryRows: ipLocRows(c.query),
                bodyTemplate: c.bodyTemplate || "",
                contentType: c.contentType || "application/json",
                addressPath: c.addressPath || "",
                countryPath: c.countryPath || "",
                provincePath: c.provincePath || "",
                cityPath: c.cityPath || "",
                ispPath: c.ispPath || "",
                timeoutMs: c.timeoutMs || 5000,
            };
        },

        ipLocPayload: function () {
            const f = this.ipLocForm;
            return {
                provider: f.provider,
                urlTemplate: (f.urlTemplate || "").trim(),
                method: f.method,
                keyField: (f.keyField || "key").trim(),
                key: f.key || "",
                header: ipLocMap(f.headerRows),
                query: ipLocMap(f.queryRows),
                bodyTemplate: f.bodyTemplate || "",
                contentType: f.contentType || "",
                addressPath: (f.addressPath || "").trim(),
                countryPath: (f.countryPath || "").trim(),
                provincePath: (f.provincePath || "").trim(),
                cityPath: (f.cityPath || "").trim(),
                ispPath: (f.ispPath || "").trim(),
                timeoutMs: Number(f.timeoutMs) || 0,
            };
        },

        onIPLocProviderChange: function () {
            const self = this;
            common.AjaxGet("/api/iploc/preset?provider=" + encodeURIComponent(this.ipLocForm.provider), function (data) {
                if (data.code !== 0) return;
                const preset = data.data || {};
                if (preset.provider === "offline") {
                    self.ipLocForm = self.ipLocFormFrom(preset);
                    return;
                }
                const keepKey = self.ipLocForm.key;
                self.ipLocForm = self.ipLocFormFrom(preset);
                self.ipLocForm.key = keepKey;
            });
        },

        ipLocAddRow: function (kind) {
            if (!this.ipLocForm[kind]) this.ipLocForm[kind] = [];
            this.ipLocForm[kind].push({ k: "", v: "" });
        },

        ipLocRemoveRow: function (kind, i) {
            const arr = this.ipLocForm[kind];
            if (!arr) return;
            if (arr.length === 1) arr.splice(i, 1, { k: "", v: "" });
            else arr.splice(i, 1);
        },

        testIPLoc: function () {
            const self = this;
            const ip = (this.ipLocTestIp || "").trim();
            if (!ip) { UI.toast("请输入测试 IP"); return; }
            this.ipLocTesting = true;
            common.AjaxPost("/api/iploc/test", { config: this.ipLocPayload(), ip: ip }, function (data) {
                self.ipLocTesting = false;
                if (data.code !== 0) {
                    self.ipLocTestResult = null;
                    self.ipLocTestRaw = "";
                    UI.toast(data.msg || "测试失败");
                    return;
                }
                self.ipLocTestResult = (data.data && data.data.result) || null;
                self.ipLocTestRaw = (data.data && data.data.raw) || "";
                if (self.ipLocTestResult && self.ipLocTestResult.address) {
                    UI.toast("测试成功：" + self.ipLocTestResult.address);
                } else {
                    UI.toast("测试未返回属地，请查看原始响应");
                }
            }, function () {
                self.ipLocTesting = false;
                UI.toast("测试失败");
            });
        },

        saveIPLoc: function () {
            const self = this;
            this.ipLocSaving = true;
            common.AjaxPost("/api/iploc/conf", this.ipLocPayload(), function (data) {
                self.ipLocSaving = false;
                if (data.code !== 0) {
                    UI.toast(data.msg || "保存失败");
                    return;
                }
                UI.toast("已保存，立即生效");
                if (self.ipLocModal) self.ipLocModal.hide();
                self.loadIPLocMeta();
                // 重新查询一次当前工具结果，避免仍显示旧来源
                if (self.active === 2 && self.params[2]) self.submit();
            }, function () {
                self.ipLocSaving = false;
                UI.toast("保存失败");
            });
        },

        clearIPLocCache: function () {
            const self = this;
            UI.confirm("清空属地缓存", "清空后再次查询会重新解析，确定继续？", function () {
                common.AjaxPost("/api/iploc/cache/clear", {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    UI.toast("缓存已清空");
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        loadIPLocMeta: function () {
            const self = this;
            common.AjaxGet("/api/iploc/meta", function (data) {
                if (data.code === 0 && data.data) self.ipLocMeta = data.data;
            });
        },
    },
});
app.mount('#app');
