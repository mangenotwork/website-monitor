const { createApp } = Vue;
const common = new Utils;

// siteWordList 把多行/逗号文本拆成词表：去空白、去空项、去重。
function siteWordList(text) {
    const out = [];
    const seen = {};
    String(text || "").split(/[\n,，、]/).forEach(function (raw) {
        const w = raw.trim();
        if (!w || seen[w]) return;
        seen[w] = true;
        out.push(w);
    });
    return out;
}

const app = createApp({
    data() {
        const params = new URLSearchParams(location.search);
        const segParam = params.get("seg");
        const segs = ["all", "monitoring", "alert", "cert", "waiting"];
        return {
            mail: Mail,
            globalSet: GlobalSet,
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
                // 词表在弹窗里用多行文本编辑，保存时再拆成数组
                keywordText: "",
                keywordExceptText: "",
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
                cert: list.filter(function (i) { return i.certStatus === 'warn' || i.certStatus === 'expired'; }).length,
                waiting: list.filter(function (i) { return i.state === 0; }).length,
            };
        },
        filtered() {
            const seg = this.seg;
            const kw = (this.kw || "").toLowerCase();
            return this.webSite.list.filter(function (i) {
                if (seg === "monitoring" && i.state !== 1) return false;
                if (seg === "alert" && i.state !== 2) return false;
                if (seg === "cert" && i.certStatus !== 'warn' && i.certStatus !== 'expired') return false;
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

        certText: function (item) {
            const st = item.certStatus;
            if (st === 'expired') return '已过期';
            if (st === 'warn') return '临期 ' + item.certDays + ' 天';
            if (st === 'ok') return item.certDays + ' 天';
            if (st === 'nohttps') return '无 HTTPS';
            return '未检测';
        },

        certClass: function (item) {
            const st = item.certStatus;
            if (st === 'expired') return 'tag danger';
            if (st === 'warn') return 'tag warn';
            if (st === 'ok') return 'tag ok';
            return 'tag neutral';
        },

        certTitle: function (item) {
            if (item.certStatus === 'nohttps') return 'HTTP 站点没有 SSL 证书';
            if (item.certStatus === 'unchecked') return '还没有证书数据，点开证书监测页可立即检测';
            return '证书剩余 ' + item.certDays + ' 天（阈值 ' + item.certLimit + ' 天）· 点击查看证书监测';
        },

        goCert: function (item) {
            if (!item || !item.hostID) return;
            location.href = '/cert?host=' + encodeURIComponent(item.hostID);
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
            const rows = [["站点", "备注", "状态", "证书", "频率(s)", "对照组", "Ping", "报警数"]];
            this.filtered.forEach(function (i) {
                rows.push([i.host, i.notes || "", i.state === 2 ? "报警" : (i.state === 1 ? "正常" : "等待探针"),
                    this.certText(i), i.monitorRate, i.contrastUrl, i.ping, i.alertCount]);
            }, this);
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
                // 老站点没有降噪字段（0），表单里显示默认值，保存后即为显式配置
                const rule = data.data.alarmRule || {};
                if (!rule.healthFailN) rule.healthFailN = 3;
                if (!rule.recoverN) rule.recoverN = 2;
                if (!rule.warmupSec) rule.warmupSec = 60;
                if (!rule.flapWindowSec) rule.flapWindowSec = 600;
                if (!rule.keywordMinHits) rule.keywordMinHits = 1;
                t.editWebsiteConf.alarmRule = rule;
                t.editWebsiteConf.keywordText = (rule.keywords || []).join("\n");
                t.editWebsiteConf.keywordExceptText = (rule.keywordExcepts || []).join("\n");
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
                webhookUrl: (t.editWebsiteConf.base.webhookUrl || '').trim(),
                uriDepth: Number(t.editWebsiteConf.scanCheckUp.uriDepth),
                scanRate: Number(t.editWebsiteConf.scanCheckUp.scanRate),
                scanBadLink: t.editWebsiteConf.scanCheckUp.scanBadLink,
                scanTDK: t.editWebsiteConf.scanCheckUp.scanTDK,
                scanExtLinks: t.editWebsiteConf.scanCheckUp.scanExtLinks,
                websiteSlowResponseTime: Number(t.editWebsiteConf.alarmRule.websiteSlowResponseTime),
                websiteSlowResponseCount: Number(t.editWebsiteConf.alarmRule.websiteSlowResponseCount),
                SSLCertificateExpire: Number(t.editWebsiteConf.alarmRule.SSLCertificateExpire),
                healthFailN: Number(t.editWebsiteConf.alarmRule.healthFailN),
                recoverN: Number(t.editWebsiteConf.alarmRule.recoverN),
                warmupSec: Number(t.editWebsiteConf.alarmRule.warmupSec),
                flapWindowSec: Number(t.editWebsiteConf.alarmRule.flapWindowSec),
                keywordAlert: !!t.editWebsiteConf.alarmRule.keywordAlert,
                keywords: siteWordList(t.editWebsiteConf.keywordText),
                keywordExcepts: siteWordList(t.editWebsiteConf.keywordExceptText),
                keywordMinHits: Number(t.editWebsiteConf.alarmRule.keywordMinHits) || 1,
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
    },
});
app.mount('#app');
