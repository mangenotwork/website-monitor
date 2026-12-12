const { createApp } = Vue;
const common = new Utils;

/* 把后端 map[string]string 转成前端可编辑的 [{k,v}] 行；空 map 保留一行空行。 */
function apiTestRows(map) {
    const rows = [];
    if (map) {
        Object.keys(map).forEach(function (k) { rows.push({ k: k, v: map[k] }); });
    }
    if (rows.length === 0) rows.push({ k: "", v: "" });
    return rows;
}

/* 把 [{k,v}] 行还原成 map，空 key 直接丢弃。 */
function apiTestMap(rows) {
    const out = {};
    (rows || []).forEach(function (row) {
        const key = (row.k || "").trim();
        if (key) out[key] = row.v == null ? "" : String(row.v);
    });
    return out;
}

function apiTestKey(prefix) {
    return prefix + "-" + Date.now() + "-" + Math.random().toString(16).slice(2, 8);
}

/*
 * 执行接口测试可能顺序跑多个用例（单个用例最长 60s），比公共 AjaxPost 的 40s 长。
 * 按用例超时之和再加余量设置客户端超时：既不会提前中断，也不至于服务端异常时无限等待。
 */
function apiTestPostLong(url, param, timeout, func, errFunc) {
    $.ajax({
        type: "post",
        url: url,
        data: JSON.stringify(param || {}),
        dataType: "json",
        async: true,
        timeout: timeout > 0 ? timeout : 0,
        success: function (data) { func(data); },
        error: function (xhr, textStatus) {
            console.log(xhr, textStatus);
            if (errFunc) errFunc(xhr, textStatus);
        },
    });
}

function apiTestCaseTimeout(c) {
    const ms = Number(c && c.timeoutMs);
    return ms > 0 ? ms : 15000;
}

function apiTestCollectionTimeout(cases) {
    let total = 0;
    (cases || []).forEach(function (c) { total += apiTestCaseTimeout(c); });
    return Math.max(60000, total + 30000);
}

const app = createApp({
    data() {
        return {
            mail: Mail,
            globalSet: GlobalSet,
            collections: [],
            currentCollectionId: "",
            cases: [],
            caseForm: null,
            activeTab: "request",
            dirty: false,
            syncing: false,
            saving: false,
            savingCollection: false,
            runningCase: false,
            runningCollection: false,
            report: null,
            reportLoading: false,
            selectedResult: null,
            runHistory: [],
            selectedRunId: "",
            collectionModal: null,

            // 请求序号：快速切换集合/用例/报告时丢弃过期响应，避免旧数据覆盖新视图
            seqCollections: 0,
            seqCases: 0,
            seqCase: 0,
            seqRuns: 0,
            seqReport: 0,

            collForm: {
                id: "", name: "", baseURL: "", note: "",
                header: [{ k: "", v: "" }],
                variables: [{ key: "", value: "", enable: true, note: "" }],
            },

            methods: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"],
            bodyTypes: [
                { value: "none", label: "无" },
                { value: "json", label: "JSON" },
                { value: "x-www-form-urlencoded", label: "表单" },
                { value: "form-data", label: "form-data" },
                { value: "xml", label: "XML" },
                { value: "text", label: "Text" },
            ],
            assertTypes: [
                { value: "status", label: "状态码" },
                { value: "resp_time", label: "响应时间(ms)" },
                { value: "json", label: "JSON 字段" },
                { value: "header", label: "响应头" },
                { value: "body_contains", label: "响应体包含" },
                { value: "body_not_contains", label: "响应体不包含" },
                { value: "body_regex", label: "响应体正则" },
            ],
            ops: [
                { value: "eq", label: "等于" },
                { value: "ne", label: "不等于" },
                { value: "contains", label: "包含" },
                { value: "not_contains", label: "不包含" },
                { value: "regex", label: "匹配正则" },
                { value: "exists", label: "存在" },
                { value: "not_exists", label: "不存在" },
                { value: "gt", label: "大于" },
                { value: "gte", label: "大于等于" },
                { value: "lt", label: "小于" },
                { value: "lte", label: "小于等于" },
            ],
            extractTypes: [
                { value: "json", label: "JSONPath" },
                { value: "header", label: "响应头" },
                { value: "regex", label: "正则" },
                { value: "cookie", label: "Cookie" },
            ],
        };
    },

    created: function () {
        const t = this;
        t.mail.getInfo();
        t.loadMeta();
        t.loadCollections();
    },

    mounted: function () {
        const el = document.getElementById("apiCollectionModal");
        if (el && window.bootstrap) {
            this.collectionModal = new bootstrap.Modal(el);
        }
    },

    methods: {
        /* ---------------- 元数据 ---------------- */
        loadMeta: function () {
            const t = this;
            common.AjaxGet("/api/apitest/meta", function (data) {
                if (data.code !== 0 || !data.data) return;
                const meta = data.data;
                if (meta.assertTypes && meta.assertTypes.length) t.assertTypes = meta.assertTypes;
                if (meta.ops && meta.ops.length) t.ops = meta.ops;
                if (meta.extractTypes && meta.extractTypes.length) t.extractTypes = meta.extractTypes;
            });
        },

        /* ---------------- 集合 ---------------- */
        loadCollections: function (selectId) {
            const t = this;
            const seq = t.seqCollections = t.seqCollections + 1;
            common.AjaxGet("/api/apitest/collections", function (data) {
                if (seq !== t.seqCollections) return;
                if (data.code !== 0) { UI.toast(data.msg || "加载集合失败"); return; }
                t.collections = data.data || [];

                if (selectId) {
                    if (t.hasCollection(selectId)) { t.selectCollection(selectId, true); return; }
                }
                if (!t.currentCollectionId && t.collections.length) {
                    t.selectCollection(t.collections[0].id, true);
                    return;
                }
                if (t.currentCollectionId && !t.hasCollection(t.currentCollectionId)) {
                    if (t.collections.length) {
                        t.selectCollection(t.collections[0].id, true);
                    } else {
                        t.clearCurrent();
                    }
                }
            }, function () { UI.toast("加载集合失败"); });
        },

        refreshCollections: function () {
            const t = this;
            const seq = t.seqCollections = t.seqCollections + 1;
            common.AjaxGet("/api/apitest/collections", function (data) {
                if (seq !== t.seqCollections) return;
                if (data.code === 0) t.collections = data.data || [];
            });
        },

        hasCollection: function (id) {
            return this.collections.some(function (c) { return c.id === id; });
        },

        clearCurrent: function () {
            this.seqCase = this.seqCase + 1;
            this.seqRuns = this.seqRuns + 1;
            this.seqReport = this.seqReport + 1;
            this.currentCollectionId = "";
            this.cases = [];
            this.caseForm = null;
            this.report = null;
            this.selectedResult = null;
            this.runHistory = [];
            this.selectedRunId = "";
        },

        selectCollection: function (id, force) {
            const t = this;
            if (!id) return;
            if (!force && id === t.currentCollectionId && t.caseForm) return;

            // 集合切换会替换当前用例编辑区，有未保存修改时先确认，避免误丢内容
            if (!force && t.dirty && t.caseForm) {
                UI.confirm("有未保存的修改", "切换集合会丢失当前用例的未保存修改，是否继续？", function () {
                    t.dirty = false;
                    t.selectCollection(id, true);
                });
                return;
            }

            t.currentCollectionId = id;
            // 使切换前发出的用例/报告请求全部失效
            t.seqCase = t.seqCase + 1;
            t.seqRuns = t.seqRuns + 1;
            t.seqReport = t.seqReport + 1;
            t.cases = [];
            t.caseForm = null;
            t.report = null;
            t.selectedResult = null;
            t.runHistory = [];
            t.selectedRunId = "";
            t.activeTab = "request";
            t.loadCases(true);
            t.loadRunHistory();
        },

        /* ---------------- 集合编辑 ---------------- */
        openCollectionModal: function (col) {
            const t = this;
            t.collForm = {
                id: col ? col.id : "",
                name: col ? col.name : "",
                baseURL: col ? (col.baseURL || "") : "",
                note: col ? (col.note || "") : "",
                header: apiTestRows(col ? col.header : null),
                variables: col && col.variables && col.variables.length
                    ? col.variables.map(function (v) {
                        return { key: v.key || "", value: v.value || "", enable: !!v.enable, note: v.note || "" };
                    })
                    : [{ key: "", value: "", enable: true, note: "" }],
            };
            t.savingCollection = false;
            if (t.collectionModal) t.collectionModal.show();
        },

        saveCollection: function () {
            const t = this;
            const name = (t.collForm.name || "").trim();
            if (!name) { UI.toast("请填写集合名称"); return; }

            const variables = (t.collForm.variables || []).filter(function (v) {
                return (v.key || "").trim() !== "";
            }).map(function (v) {
                return { key: (v.key || "").trim(), value: v.value || "", enable: !!v.enable, note: v.note || "" };
            });

            const payload = {
                name: name,
                note: (t.collForm.note || "").trim(),
                baseURL: (t.collForm.baseURL || "").trim(),
                header: apiTestMap(t.collForm.header),
                variables: variables,
            };

            const editingId = t.collForm.id;
            const api = editingId
                ? "/api/apitest/collection/edit/" + editingId
                : "/api/apitest/collection/add";

            t.savingCollection = true;
            common.AjaxPost(api, payload, function (data) {
                t.savingCollection = false;
                if (data.code !== 0) { UI.toast(data.msg || "保存集合失败"); return; }
                if (t.collectionModal) t.collectionModal.hide();
                UI.toast("集合已保存");

                const saved = data.data || {};
                if (editingId) {
                    if (editingId === t.currentCollectionId) {
                        // 直接替换本地集合对象，避免重新拉列表时把当前用例的未保存修改冲掉
                        t.collections = t.collections.map(function (c) { return c.id === saved.id ? saved : c; });
                    } else {
                        t.refreshCollections();
                    }
                    return;
                }

                // 新建集合会切换过去：当前用例有未保存修改时先确认
                if (t.dirty && t.caseForm) {
                    t.refreshCollections();
                    UI.confirm("有未保存的修改", "切换到新集合会丢失当前用例的修改，是否继续？", function () {
                        t.dirty = false;
                        t.loadCollections(saved.id);
                    });
                    return;
                }
                t.loadCollections(saved.id);
            }, function () {
                t.savingCollection = false;
                UI.toast("保存集合失败");
            });
        },

        addCollRow: function (kind) {
            if (kind === "header") this.collForm.header.push({ k: "", v: "" });
            else this.collForm.variables.push({ key: "", value: "", enable: true, note: "" });
        },

        removeCollRow: function (kind, i) {
            const arr = kind === "header" ? this.collForm.header : this.collForm.variables;
            if (!arr) return;
            if (arr.length === 1) {
                if (kind === "header") arr.splice(i, 1, { k: "", v: "" });
                else arr.splice(i, 1, { key: "", value: "", enable: true, note: "" });
                return;
            }
            arr.splice(i, 1);
        },

        deleteCollection: function (col) {
            const t = this;
            if (!col) return;
            UI.confirm("删除集合", "将同时删除该集合下的所有用例与执行报告，且不可恢复。确定删除？", function () {
                common.AjaxPost("/api/apitest/collection/del/" + col.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    UI.toast("集合已删除");
                    if (t.currentCollectionId === col.id) {
                        t.clearCurrent();
                        t.loadCollections();
                    } else {
                        t.refreshCollections();
                    }
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        /* ---------------- 用例 ---------------- */
        loadCases: function (autoSelect, cb) {
            const t = this;
            if (!t.currentCollectionId) return;
            const colID = t.currentCollectionId;
            const seq = t.seqCases = t.seqCases + 1;
            common.AjaxGet("/api/apitest/cases/" + colID, function (data) {
                if (seq !== t.seqCases || colID !== t.currentCollectionId) return;
                if (data.code !== 0) { UI.toast(data.msg || "加载用例失败"); if (cb) cb(); return; }
                t.cases = data.data || [];
                if (autoSelect) {
                    if (t.cases.length) t.selectCase(t.cases[0].id);
                    else t.newCase();
                }
                if (cb) cb();
            }, function () { if (seq !== t.seqCases) return; UI.toast("加载用例失败"); if (cb) cb(); });
        },

        blankCase: function () {
            return {
                id: "", collectionId: this.currentCollectionId,
                name: "新建用例", note: "", method: "GET", url: "",
                header: [{ k: "", v: "" }],
                query: [{ k: "", v: "" }],
                bodyType: "none", bodyJson: "", bodyText: "",
                bodyFormData: [{ k: "", v: "" }],
                bodyXWWWForm: [{ k: "", v: "" }],
                timeoutMs: 15000,
                assertions: [], extractors: [], sort: 0,
            };
        },

        newCase: function (force) {
            if (!this.currentCollectionId) return;
            const t = this;
            if (!force && t.dirty && t.caseForm) {
                UI.confirm("有未保存的修改", "新建用例会丢失当前用例的未保存修改，是否继续？", function () {
                    t.dirty = false;
                    t.newCase(true);
                });
                return;
            }
            this.syncing = true;
            this.caseForm = this.blankCase();
            this.selectedResult = null;
            this.activeTab = "request";
            this.dirty = false;
            setTimeout(function () { t.syncing = false; t.dirty = false; }, 0);
        },

        fromCase: function (data) {
            return {
                id: data.id || "",
                collectionId: data.collectionId || this.currentCollectionId,
                name: data.name || "",
                note: data.note || "",
                method: data.method || "GET",
                url: data.url || "",
                header: apiTestRows(data.header),
                query: apiTestRows(data.query),
                bodyType: data.bodyType || "none",
                bodyJson: data.bodyJson || "",
                bodyText: data.bodyText || "",
                bodyFormData: apiTestRows(data.bodyFormData),
                bodyXWWWForm: apiTestRows(data.bodyXWWWForm),
                timeoutMs: data.timeoutMs || 15000,
                assertions: (data.assertions || []).map(function (a) {
                    return {
                        _key: a.id || apiTestKey("a"),
                        id: a.id || "",
                        enable: !!a.enable,
                        type: a.type || "status",
                        target: a.target || "",
                        op: a.op || "eq",
                        expected: a.expected || "",
                    };
                }),
                extractors: (data.extractors || []).map(function (ex) {
                    return {
                        _key: ex.id || apiTestKey("e"),
                        id: ex.id || "",
                        enable: !!ex.enable,
                        type: ex.type || "json",
                        name: ex.name || "",
                        expression: ex.expression || "",
                    };
                }),
                sort: data.sort || 0,
            };
        },

        selectCase: function (id, force) {
            const t = this;
            if (!t.currentCollectionId || !id) return;
            // 点击已经选中的用例不要重新加载，否则会把未保存的编辑内容冲掉
            if (!force && t.caseForm && t.caseForm.id === id) return;
            if (!force && t.dirty && t.caseForm) {
                UI.confirm("有未保存的修改", "切换用例会丢失当前修改，是否继续？", function () {
                    t.dirty = false;
                    t.selectCase(id, true);
                });
                return;
            }
            const colID = t.currentCollectionId;
            const seq = t.seqCase = t.seqCase + 1;
            common.AjaxGet("/api/apitest/case/" + colID + "/" + id, function (data) {
                if (seq !== t.seqCase || colID !== t.currentCollectionId) return;
                if (data.code !== 0) { UI.toast(data.msg || "加载用例失败"); return; }
                t.syncing = true;
                t.caseForm = t.fromCase(data.data);
                t.selectedResult = null;
                t.activeTab = "request";
                setTimeout(function () { t.syncing = false; t.dirty = false; }, 0);
            }, function () { if (seq === t.seqCase) UI.toast("加载用例失败"); });
        },

        deleteCase: function (c) {
            const t = this;
            if (!c || !t.currentCollectionId) return;
            UI.confirm("删除用例", "确定删除用例「" + (c.name || "") + "」？", function () {
                common.AjaxPost("/api/apitest/case/del/" + t.currentCollectionId + "/" + c.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    UI.toast("用例已删除");
                    const wasCurrent = t.caseForm && t.caseForm.id === c.id;
                    if (wasCurrent) t.dirty = false;
                    t.loadCases(false, function () {
                        if (wasCurrent) {
                            if (t.cases.length) t.selectCase(t.cases[0].id, true);
                            else t.newCase(true);
                        }
                    });
                    t.refreshCollections();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        casePayload: function () {
            const f = this.caseForm || {};
            return {
                id: f.id || "",
                name: (f.name || "").trim(),
                note: (f.note || "").trim(),
                method: f.method || "GET",
                url: (f.url || "").trim(),
                header: apiTestMap(f.header),
                query: apiTestMap(f.query),
                bodyType: f.bodyType || "none",
                bodyJson: f.bodyJson || "",
                bodyText: f.bodyText || "",
                bodyFormData: apiTestMap(f.bodyFormData),
                bodyXWWWForm: apiTestMap(f.bodyXWWWForm),
                timeoutMs: Number(f.timeoutMs) || 0,
                assertions: (f.assertions || []).map(function (a) {
                    return {
                        id: a.id || "",
                        enable: !!a.enable,
                        type: a.type || "",
                        target: a.target || "",
                        op: a.op || "",
                        expected: a.expected || "",
                    };
                }),
                extractors: (f.extractors || []).map(function (ex) {
                    return {
                        id: ex.id || "",
                        enable: !!ex.enable,
                        type: ex.type || "",
                        name: (ex.name || "").trim(),
                        expression: (ex.expression || "").trim(),
                    };
                }),
                sort: Number(f.sort) || 0,
            };
        },

        saveCase: function (onDone, silent) {
            const t = this;
            if (!t.caseForm || !t.currentCollectionId) return;
            const payload = t.casePayload();
            if (!payload.name) { UI.toast("请填写用例名称"); return; }
            if (!payload.url) { UI.toast("请填写请求地址"); return; }

            const colID = t.currentCollectionId;
            t.saving = true;
            common.AjaxPost("/api/apitest/case/save/" + colID, payload, function (data) {
                t.saving = false;
                if (data.code !== 0) { UI.toast(data.msg || "保存用例失败"); return; }
                // 保存期间切换了集合：不要把结果写进新的编辑区
                if (colID !== t.currentCollectionId) return;

                const saved = data.data || {};
                t.syncing = true;
                t.caseForm.id = saved.id || t.caseForm.id;
                t.caseForm.collectionId = saved.collectionId || t.currentCollectionId;
                t.caseForm.sort = saved.sort || t.caseForm.sort;
                // 同步后端补齐的断言/提取器 ID，避免下次保存重复生成
                if (saved.assertions && saved.assertions.length === t.caseForm.assertions.length) {
                    saved.assertions.forEach(function (a, i) { t.caseForm.assertions[i].id = a.id || ""; });
                }
                if (saved.extractors && saved.extractors.length === t.caseForm.extractors.length) {
                    saved.extractors.forEach(function (ex, i) { t.caseForm.extractors[i].id = ex.id || ""; });
                }
                setTimeout(function () { t.syncing = false; t.dirty = false; }, 0);

                if (!silent) UI.toast("用例已保存");
                t.loadCases(false);
                t.refreshCollections();
                if (onDone) onDone(saved);
            }, function () {
                t.saving = false;
                UI.toast("保存用例失败");
            });
        },

        /* ---------------- 执行 ---------------- */
        runCase: function () {
            const t = this;
            if (!t.caseForm) return;

            const doRun = function () {
                if (!t.caseForm || !t.caseForm.id) return;
                const colID = t.currentCollectionId;
                const caseID = t.caseForm.id;
                t.runningCase = true;
                apiTestPostLong("/api/apitest/run/case/" + colID + "/" + caseID,
                    { vars: {}, stopOnFail: false }, apiTestCaseTimeout(t.caseForm) + 30000, function (data) {
                        t.runningCase = false;
                        if (data.code !== 0) { UI.toast(data.msg || "执行失败"); return; }
                        if (colID !== t.currentCollectionId) return;
                        t.showReport(data.data);
                    }, function () {
                        t.runningCase = false;
                        UI.toast("执行失败");
                    });
            };

            if (t.dirty || !t.caseForm.id) t.saveCase(doRun, true);
            else doRun();
        },

        runCollection: function () {
            const t = this;
            if (!t.currentCollectionId || !t.cases.length) return;

            const post = function () {
                const colID = t.currentCollectionId;
                t.runningCollection = true;
                apiTestPostLong("/api/apitest/run/collection/" + colID,
                    { vars: {}, stopOnFail: false }, apiTestCollectionTimeout(t.cases), function (data) {
                        t.runningCollection = false;
                        if (data.code !== 0) { UI.toast(data.msg || "执行失败"); return; }
                        if (colID !== t.currentCollectionId) return;
                        t.showReport(data.data);
                    }, function () {
                        t.runningCollection = false;
                        UI.toast("执行失败");
                    });
            };

            if (t.caseForm && t.dirty) t.saveCase(post, true);
            else post();
        },

        showReport: function (run) {
            const t = this;
            t.report = run;
            t.selectedResult = run && run.cases && run.cases.length ? run.cases[0] : null;
            t.selectedRunId = run.id;
            t.activeTab = "report";
            t.loadRunHistory();
            t.refreshCollections();
            UI.toast(run.status === "pass" ? "执行通过" : (run.status === "fail" ? "存在失败断言" : "执行出错，请查看报告"));
        },

        loadRunHistory: function () {
            const t = this;
            if (!t.currentCollectionId) return;
            const colID = t.currentCollectionId;
            const seq = t.seqRuns = t.seqRuns + 1;
            common.AjaxGet("/api/apitest/runs/" + colID, function (data) {
                if (seq !== t.seqRuns || colID !== t.currentCollectionId) return;
                if (data.code !== 0) return;
                t.runHistory = data.data || [];
            });
        },

        loadReport: function (runId) {
            const t = this;
            const seq = t.seqReport = t.seqReport + 1;
            if (!runId) {
                t.report = null;
                t.selectedResult = null;
                return;
            }
            const colID = t.currentCollectionId;
            t.reportLoading = true;
            common.AjaxGet("/api/apitest/run/" + colID + "/" + runId, function (data) {
                if (seq !== t.seqReport || colID !== t.currentCollectionId) return;
                t.reportLoading = false;
                if (data.code !== 0) { UI.toast(data.msg || "加载报告失败"); return; }
                t.report = data.data;
                t.selectedResult = t.report && t.report.cases && t.report.cases.length ? t.report.cases[0] : null;
                t.selectedRunId = runId;
            }, function () {
                if (seq !== t.seqReport) return;
                t.reportLoading = false;
                UI.toast("加载报告失败");
            });
        },

        deleteReport: function () {
            const t = this;
            if (!t.report) return;
            UI.confirm("删除执行报告", "删除后不可恢复，确定删除这份执行报告？", function () {
                common.AjaxPost("/api/apitest/run/del/" + t.currentCollectionId + "/" + t.report.id, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "删除失败"); return; }
                    UI.toast("报告已删除");
                    t.report = null;
                    t.selectedResult = null;
                    t.selectedRunId = "";
                    t.loadRunHistory();
                    t.refreshCollections();
                }, function () { UI.toast("删除失败"); });
            }, true);
        },

        clearReportHistory: function () {
            const t = this;
            if (!t.currentCollectionId) return;
            UI.confirm("清空执行记录", "将删除该集合的全部执行报告，且不可恢复。确定继续？", function () {
                common.AjaxPost("/api/apitest/run/clear/" + t.currentCollectionId, {}, function (data) {
                    if (data.code !== 0) { UI.toast(data.msg || "清空失败"); return; }
                    UI.toast("执行记录已清空");
                    t.report = null;
                    t.selectedResult = null;
                    t.selectedRunId = "";
                    t.runHistory = [];
                    t.refreshCollections();
                }, function () { UI.toast("清空失败"); });
            }, true);
        },

        /* ---------------- 断言 / 提取编辑 ---------------- */
        addAssertion: function () {
            if (!this.caseForm) return;
            this.caseForm.assertions.push({
                _key: apiTestKey("a"), id: "", enable: true,
                type: "status", target: "", op: "eq", expected: "200",
            });
        },

        removeAssertion: function (i) {
            this.caseForm.assertions.splice(i, 1);
        },

        addExtractor: function () {
            if (!this.caseForm) return;
            this.caseForm.extractors.push({
                _key: apiTestKey("e"), id: "", enable: true,
                type: "json", name: "token", expression: "$.data.token",
            });
        },

        removeExtractor: function (i) {
            this.caseForm.extractors.splice(i, 1);
        },

        addRow: function (kind) {
            if (!this.caseForm) return;
            this.caseForm[kind].push({ k: "", v: "" });
        },

        removeRow: function (kind, i) {
            const arr = this.caseForm ? this.caseForm[kind] : null;
            if (!arr) return;
            if (arr.length === 1) arr.splice(i, 1, { k: "", v: "" });
            else arr.splice(i, 1);
        },

        assertHasOp: function (type) {
            return type === "status" || type === "resp_time" || type === "json" || type === "header";
        },

        assertNeedsTarget: function (type) {
            return type === "json" || type === "header";
        },

        assertOpOptions: function (type) {
            if (type === "status" || type === "resp_time") {
                return this.ops.filter(function (op) {
                    return ["eq", "ne", "gt", "gte", "lt", "lte"].indexOf(op.value) !== -1;
                });
            }
            if (type === "header") {
                // 响应头只支持文本比较；gt/lt 这类数值操作运行时会永远失败
                return this.ops.filter(function (op) {
                    return ["eq", "ne", "contains", "not_contains", "regex", "exists", "not_exists"].indexOf(op.value) !== -1;
                });
            }
            if (type === "json") return this.ops;
            return [];
        },

        onAssertTypeChange: function (a) {
            if (!a) return;
            if (a.type === "resp_time") a.op = "lt";
            else if (a.type === "json" || a.type === "header") a.op = "eq";
            else if (a.type === "status") a.op = "eq";
            else a.op = "";
            if (!this.assertNeedsTarget(a.type)) a.target = "";
        },

        assertExpectedPlaceholder: function (type) {
            switch (type) {
                case "status": return "期望状态码，如 200 或 2xx";
                case "resp_time": return "最大毫秒数，如 500";
                case "json": return "期望值，如 0 或 Alice";
                case "header": return "期望值";
                case "body_contains": return "响应体应包含的文本";
                case "body_not_contains": return "响应体不应包含的文本";
                case "body_regex": return "正则表达式";
            }
            return "期望值";
        },

        assertHint: function (type) {
            switch (type) {
                case "status": return "支持 2xx 与 200,201,204";
                case "resp_time": return "单位 ms";
                case "json": return "JsonPath 定位字段";
                case "header": return "响应头名";
                case "body_contains": return "子串匹配";
                case "body_not_contains": return "子串匹配";
                case "body_regex": return "匹配响应体";
            }
            return "";
        },

        assertTypeLabel: function (type) {
            const hit = this.assertTypes.filter(function (t) { return t.value === type; });
            return hit.length ? hit[0].label : (type || "—");
        },

        extractPlaceholder: function (type) {
            switch (type) {
                case "json": return "JsonPath，如 $.data.token";
                case "header": return "响应头名，如 Authorization";
                case "regex": return "正则，优先取第一个捕获组";
                case "cookie": return "Cookie 名";
            }
            return "表达式";
        },

        extractHint: function (type) {
            switch (type) {
                case "json": return "JsonPath 取值";
                case "header": return "响应头值";
                case "regex": return "捕获组 1";
                case "cookie": return "Cookie 值";
            }
            return "";
        },

        /* ---------------- 视图工具 ---------------- */
        openTab: function (tab) {
            const t = this;
            t.activeTab = tab;
            if (tab === "report" && !t.report && t.runHistory.length) {
                t.loadReport(t.runHistory[0].id);
            }
        },

        methodClass: function (m) {
            const v = (m || "GET").toLowerCase();
            return v === "delete" ? "delete" : v;
        },

        runDot: function (col) {
            if (!col || !col.lastRunAt) return "";
            if (col.lastRunStatus === "pass") return "ok";
            if (col.lastRunStatus === "error") return "error";
            return "fail";
        },

        statusLabel: function (status) {
            if (status === "pass") return "通过";
            if (status === "fail") return "失败";
            if (status === "error") return "错误";
            return "未执行";
        },

        resultTagClass: function (status) {
            if (status === "pass") return "ok";
            if (status === "fail") return "danger";
            if (status === "error") return "warn";
            return "neutral";
        },

        caseStatus: function (id) {
            if (!this.report || !this.report.cases) return "";
            const hit = this.report.cases.filter(function (r) { return r.caseId === id; });
            return hit.length ? hit[0].status : "";
        },

        selectedAssertTotal: function () {
            return this.selectedResult && this.selectedResult.assertions ? this.selectedResult.assertions.length : 0;
        },

        selectedAssertPassCount: function () {
            if (!this.selectedResult || !this.selectedResult.assertions) return 0;
            return this.selectedResult.assertions.filter(function (a) { return a.pass; }).length;
        },

        fmtTime: function (ts) { return UI.fmtTime(ts); },

        fmtSize: function (n) {
            const size = Number(n) || 0;
            if (size < 1024) return size + " B";
            if (size < 1024 * 1024) return (size / 1024).toFixed(1) + " KB";
            return (size / 1024 / 1024).toFixed(1) + " MB";
        },

        copyText: function (text) { UI.copy(text || ""); },
    },

    computed: {
        currentCollection: function () {
            const id = this.currentCollectionId;
            const hit = this.collections.filter(function (c) { return c.id === id; });
            return hit.length ? hit[0] : null;
        },
        totalCases: function () {
            return this.collections.reduce(function (sum, c) { return sum + (c.caseCount || 0); }, 0);
        },
        enabledAssertCount: function () {
            if (!this.caseForm) return 0;
            return this.caseForm.assertions.filter(function (a) { return a.enable; }).length;
        },
        enabledExtractCount: function () {
            if (!this.caseForm) return 0;
            return this.caseForm.extractors.filter(function (ex) { return ex.enable; }).length;
        },
    },

    watch: {
        caseForm: {
            deep: true,
            handler: function () {
                if (this.syncing) return;
                if (this.caseForm) this.dirty = true;
            },
        },
    },
});

app.mount('#app');
