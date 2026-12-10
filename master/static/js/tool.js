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
    { id: 1, group: "站点分析", name: "TDK 与图标", icon: "layers", key: "url", placeholder: "https://www.example.com", desc: "获取网页的 Title、Description、Keywords 与 favicon" },
    { id: 8, group: "站点分析", name: "站点信息", icon: "globe", key: "host", placeholder: "www.example.com", desc: "采集标题、DNS、IP 属地、证书、备案与 Whois" },
    { id: 2, group: "网络", name: "IP 属地", icon: "zap", key: "ip", placeholder: "223.5.5.5 或 https://example.com", desc: "查询 IP 或域名的地理位置与运营商（支持带 http/https 的完整地址）" },
    { id: 3, group: "网络", name: "DNS 查询", icon: "server", key: "host", placeholder: "www.example.com", desc: "使用本地与公共 DNS 解析域名，对比解析结果与耗时" },
    { id: 6, group: "网络", name: "在线 Ping", icon: "activity", key: "ip", placeholder: "223.5.5.5 或 https://example.com", desc: "连续发起 4 次 ICMP 探测（支持 IP、域名与完整 URL）" },
    { id: 4, group: "域名与证书", name: "Whois", icon: "search", key: "host", placeholder: "example.com", desc: "查询域名注册信息与 IANA 根服务器响应" },
    { id: 5, group: "域名与证书", name: "ICP备案号提取", icon: "book", key: "host", placeholder: "example.com", desc: "抓取网站页面并从页脚提取 ICP 备案号，同时提取公司信息与联系方式" },
    { id: 7, group: "域名与证书", name: "SSL 证书", icon: "shield", key: "url", placeholder: "https://www.example.com", desc: "获取证书有效期、颁发者、算法与备用域名" },
];

const API = {
    1: function (v) { return "/api/tool/website/tdki?url=" + encodeURIComponent(v); },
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
            tools: TOOLS,
            active: 1,
            params: { 1: "", 2: "", 3: "", 4: "", 5: "", 6: "", 7: "", 8: "" },
            icpDeep: false,
            result: {},
            loading: false,
            error: "",
            historyList: [],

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
        groups() {
            const names = [];
            const map = {};
            this.tools.forEach(function (t) {
                if (!map[t.group]) { map[t.group] = []; names.push(t.group); }
                map[t.group].push(t);
            });
            return names.map(function (n) { return { name: n, tools: map[n] }; });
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
    },

    created: function () {
        this.mail.getInfo();
        this.loadHistory(this.active);
        this.loadIPLocMeta();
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
            this.loadHistory(id);
        },

        submit: function () {
            const self = this;
            const id = this.active;
            const value = (this.params[id] || "").trim();
            if (!value) { UI.toast("请输入查询内容"); return; }
            if (this.loading) return;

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
            common.AjaxPost("/api/tool/history/clear?toolID=" + this.active, {}, function () {
                self.historyList = [];
                UI.toast("已清空历史");
            });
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
