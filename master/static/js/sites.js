const { createApp } = Vue;
const common = new Utils;

const app = createApp({
    data() {
        const params = new URLSearchParams(location.search);
        const segParam = params.get("seg");
        const segs = ["all", "monitoring", "alert", "waiting"];
        return {
            mail: Mail,
            webSite: AddWebSite,
            site: newSiteDetail(),
            kw: params.get("kw") || "",
            seg: segs.indexOf(segParam) !== -1 ? segParam : "all",
            selected: [],
            busy: false,
            editWebsiteConf: {
                hostId: "",
                busy: false,
                confApi: function () { return "/api/website/conf/" + this.hostId; },
                editApi: function () { return "/api/website/edit/" + this.hostId; },
                base: {},
                alarmRule: {},
                scanCheckUp: {},
            },
        }
    },

    watch: {
        kw: function () {
            this.selected = [];
            this.resetTableScroll();
        },
    },

    computed: {
        counts() {
            const list = this.webSite.list;
            return {
                all: list.length,
                monitoring: list.filter(function (i) { return i.state === 1; }).length,
                alert: list.filter(function (i) { return i.state === 2; }).length,
                waiting: list.filter(function (i) { return i.state === 0; }).length,
            };
        },
        filtered() {
            const seg = this.seg;
            const kw = (this.kw || "").toLowerCase();
            return this.webSite.list.filter(function (i) {
                if (seg === "monitoring" && i.state !== 1) return false;
                if (seg === "alert" && i.state !== 2) return false;
                if (seg === "waiting" && i.state !== 0) return false;
                if (kw) {
                    const text = ((i.host || "") + " " + (i.notes || "")).toLowerCase();
                    if (text.indexOf(kw) === -1) return false;
                }
                return true;
            });
        },
        selectedCount() { return this.selected.length; },
        allSelected() {
            if (this.filtered.length === 0) return false;
            const self = this;
            return this.filtered.every(function (i) { return self.selected.indexOf(i.hostID) !== -1; });
        },
    },

    created: function () {
        this.mail.getInfo();
        this.webSite.getList();
    },

    methods: {
        setSeg: function (seg) {
            this.seg = seg;
            this.selected = [];
            this.resetTableScroll();
            const u = new URL(location.href);
            if (seg === "all") u.searchParams.delete("seg");
            else u.searchParams.set("seg", seg);
            try { history.replaceState(null, "", u); } catch (e) { }
        },

        resetTableScroll: function () {
            const el = this.$refs.tableWrap;
            if (el) el.scrollTop = 0;
        },

        statusText: function (item) {
            if (item.state === 2) return "报警 " + item.alertCount;
            if (item.state === 1) return "正常";
            return "等待探针";
        },

        statusClass: function (item) {
            if (item.state === 2) return "danger";
            if (item.state === 1) return "ok";
            return "wait";
        },

        openSite: function (item) {
            this.site.openAt(item.hostID, item.host);
        },

        toggle: function (item) {
            const i = this.selected.indexOf(item.hostID);
            if (i === -1) this.selected.push(item.hostID);
            else this.selected.splice(i, 1);
        },

        toggleAll: function (e) {
            if (e.target.checked) {
                this.selected = this.filtered.map(function (i) { return i.hostID; });
            } else {
                this.selected = [];
            }
        },

        clearSel: function () {
            this.selected = [];
        },

        bulkDelete: function () {
            const self = this;
            const ids = this.selected.slice();
            if (ids.length === 0 || this.busy) return;

            UI.confirm("批量删除监测", "将删除选中的 " + ids.length + " 个站点及其全部监测配置，此操作不可撤销。", async function () {
                self.busy = true;
                let ok = 0;
                let fail = 0;

                for (let i = 0; i < ids.length; i++) {
                    try {
                        const resp = await fetch("/api/website/delete/" + ids[i], { method: "POST" });
                        const data = await resp.json();
                        if (data.code === 0) ok++;
                        else fail++;
                    } catch (e) {
                        fail++;
                    }
                }

                self.busy = false;
                self.selected = [];

                if (fail === 0) UI.toast("已删除 " + ok + " 个站点");
                else UI.toast("删除完成：成功 " + ok + " 个，失败 " + fail + " 个");

                if (ok > 0) setTimeout(function () { location.reload(); }, 600);
            }, true);
        },

        exportCsv: function () {
            const rows = [["站点", "备注", "状态", "频率(s)", "对照组", "Ping", "报警数"]];
            this.filtered.forEach(function (i) {
                rows.push([i.host, i.notes || "", i.state === 2 ? "报警" : (i.state === 1 ? "正常" : "等待探针"),
                    i.monitorRate, i.contrastUrl, i.ping, i.alertCount]);
            });
            const csv = rows.map(function (r) {
                return r.map(function (v) {
                    const s = String(v == null ? "" : v);
                    return '"' + s.replace(/"/g, '""') + '"';
                }).join(",");
            }).join("\r\n");
            const blob = new Blob(["\ufeff" + csv], { type: "text/csv;charset=utf-8" });
            const a = document.createElement("a");
            a.href = URL.createObjectURL(blob);
            a.download = "sites-" + new Date().toISOString().slice(0, 10) + ".csv";
            a.click();
            URL.revokeObjectURL(a.href);
            UI.toast("已导出 " + this.filtered.length + " 条");
        },

        openEditWebsiteConf: function (hostId) {
            const t = this;
            t.editWebsiteConf.hostId = hostId;
            common.AjaxGet(t.editWebsiteConf.confApi(), function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "获取配置失败"); return; }
                t.editWebsiteConf.base = data.data.base;
                t.editWebsiteConf.alarmRule = data.data.alarmRule;
                t.editWebsiteConf.scanCheckUp = data.data.scanCheckUp;
                bootstrap.Modal.getOrCreateInstance(document.getElementById("setAlertModal")).show();
            }, function () {
                UI.toast("获取配置失败，请稍后重试");
            });
        },

        editWebsiteConfSubmit: function () {
            const t = this;
            if (t.editWebsiteConf.busy) return;

            const param = {
                host: t.editWebsiteConf.base.host,
                notes: t.editWebsiteConf.base.notes,
                monitorRate: Number(t.editWebsiteConf.base.monitorRate),
                contrastUrl: t.editWebsiteConf.base.contrastUrl,
                contrastTime: Number(t.editWebsiteConf.base.contrastTime),
                ping: t.editWebsiteConf.base.ping,
                pingTime: Number(t.editWebsiteConf.base.pingTime),
                monitorProbes: (t.editWebsiteConf.base.monitorProbes || '').trim(),
                webhookUrl: (t.editWebsiteConf.base.webhookUrl || '').trim(),
                uriDepth: Number(t.editWebsiteConf.scanCheckUp.uriDepth),
                scanRate: Number(t.editWebsiteConf.scanCheckUp.scanRate),
                scanBadLink: t.editWebsiteConf.scanCheckUp.scanBadLink,
                scanTDK: t.editWebsiteConf.scanCheckUp.scanTDK,
                scanExtLinks: t.editWebsiteConf.scanCheckUp.scanExtLinks,
                websiteSlowResponseTime: Number(t.editWebsiteConf.alarmRule.websiteSlowResponseTime),
                websiteSlowResponseCount: Number(t.editWebsiteConf.alarmRule.websiteSlowResponseCount),
                SSLCertificateExpire: Number(t.editWebsiteConf.alarmRule.SSLCertificateExpire),
            };
            t.editWebsiteConf.busy = true;
            common.AjaxPost(t.editWebsiteConf.editApi(), param, function (data) {
                t.editWebsiteConf.busy = false;
                UI.toast(data.msg || "");
                if (data.code === 0) {
                    bootstrap.Modal.getOrCreateInstance(document.getElementById("setAlertModal")).hide();
                    t.webSite.getList();
                    if (t.site.info) t.site.loadInfo();
                }
            }, function () {
                t.editWebsiteConf.busy = false;
                UI.toast("保存失败，请检查网络后重试");
            });
        },

        copy: function (text) {
            UI.copy(text);
        },

        shortHost: function (text) {
            return UI.shortHost(text);
        },

        // logUri 日志里的监测地址：
        // Health 阶段 uri 就是站点首页，显示“站点首页”避免每行重复一长串 host；
        // Random / Point 阶段必须显示具体 URL，才能定位是哪条链接出了问题。
        logUri: function (l) {
            const uri = (l && l.Uri) || "";
            if (!uri) return "—";
            const type = (l && l.UriType) || "";
            if (type === "Health") {
                try {
                    const u = new URL(uri);
                    let host = "";
                    try { host = new URL(this.site.host || "").host; } catch (e) { }
                    const path = (u.pathname || "/") + (u.search || "");
                    if (!host || u.host === host) {
                        return path === "/" ? "站点首页" : path;
                    }
                } catch (e) { }
            }
            return uri;
        },

        // logUriTitle 悬浮提示里始终给完整地址，方便复制排查。
        logUriTitle: function (l) {
            return (l && l.Uri) || "";
        },
    },
});
app.mount('#app');
