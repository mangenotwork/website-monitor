const { createApp, ref } = Vue;
const common = new Utils;
const app = createApp({
    data() {
        return {
            mail: Mail,
            webSite: AddWebSite,
            bodyType: "json",
            param: {
                reqId: "",
                name : "新建请求",
                note : "",
                method : "GET",
                url : "",
                header : {},
                bodyType : "",
                bodyJson : "",
                bodyFromData : {},
                bodyXWWWFrom : {},
                bodyXml : "",
                bodyText : "",
            },
            resp:{},
            historyKw: "",
            history: {
                api: "/api/requester/history/list",
                list: [],
            },
            historyLoading: false,
            sending: false,
            nowReqList: {
                api: "/api/requester/list",
                list: [],
                len: 0,
            },
            createTabApi: "/api/requester/create/tab",
            getNowApi: function (id) { return "/api/requester/data/"+id; },
            closeTabApi: function (id) { return "/api/requester/close/tab/"+id; },
            deleteHistoryApi: function (id) { return  "/api/requester/history/delete/"+id; },
        }
    },
    created:function(){
        let t = this;
        t.mail.getInfo();

        t.getHistory();
        t.getNowReqList();
    },
    destroyed:function () {
    },
    methods: {
        getHistory: function (cb) {
            let t = this;
            t.historyLoading = true;
            common.AjaxGet(t.history.api, function (data) {
                t.historyLoading = false;
                if (data.code === 0) {
                    t.history.list = data.data || [];
                }
                if (cb) cb();
            }, function () {
                t.historyLoading = false;
                if (cb) cb();
            });
        },
        getNowReqList: function () {
            let t = this;
            common.AjaxGet(t.nowReqList.api, function (data) {
                if (data.code === 0) {
                    t.nowReqList.list = data.data;
                    t.nowReqList.len = t.nowReqList.list.length;
                    if (t.nowReqList.len === 0) {
                       t.createTab();
                    }else {
                        t.param.reqId = t.nowReqList.list[0].id;
                        t.getNow();
                    }
                }
            });
        },
        openTab: function (id) {
            let t = this;
            t.param.reqId = id;

            for (let i = 0; i < t.nowReqList.list.length; i++) {
                t.nowReqList.list[i].isNow = t.nowReqList.list[i].id === id;
            }
            t.getNow();
        },
        closeTab: function (id) {
            let t = this;
            common.AjaxPost(t.closeTabApi(id), {}, function (data){
                if (data.code !== 0) { UI.toast(data.msg || "关闭标签失败"); return; }

                const wasActive = t.param.reqId === id;
                let idx = -1;
                for (let i = 0; i < t.nowReqList.list.length; i++) {
                    if (t.nowReqList.list[i].id === id) { idx = i; break; }
                }
                if (idx !== -1) t.nowReqList.list.splice(idx, 1);

                if (t.nowReqList.list.length === 0) {
                    t.getNowReqList();
                    return;
                }
                if (idx === -1) {
                    if (wasActive) t.getNowReqList();
                    return;
                }
                if (wasActive) {
                    const next = t.nowReqList.list[Math.min(idx, t.nowReqList.list.length - 1)];
                    t.openTab(next.id);
                }
            });
        },
        createTab: function () {
            let t = this;
            common.AjaxPost(t.createTabApi, {}, function (data){
                if (data.code === 0) {
                    t.getNowReqList()
                    $('.gdtiao').scrollLeft(0);
                }
            });
        },
        getNow: function () {
          let t = this;
          common.AjaxGet(t.getNowApi(t.param.reqId), function (data) {
              if (data.code === 0) {
                  console.log(data.data);
                  t.resp = data.data;
                  t.param.name = data.data.name;
                  t.param.note = data.data.note;
                  t.param.method = data.data.method;
                  t.param.url = data.data.url;
                  t.param.header = data.data.header;
                  // t.param.bodyType = data.data.bodyType;
                  // t.param.bodyJson = data.data.bodyJson;
                  // t.param.bodyFromData = data.data.bodyFromData;
                  // t.param.bodyXWWWFrom = ""
                  // t.param.bodyXml = ""
                  // t.param.bodyText = "",
              }
          });
        },
        deleteHistory: function (id) {
            let t = this;
            UI.confirm("删除历史请求", "删除后不可恢复，确定删除这条历史记录？", function () {
                common.AjaxPost(t.deleteHistoryApi(id), {}, function (data){
                    if (data.code === 0) {
                        t.getHistory();
                    } else {
                        UI.toast(data.msg || "删除失败");
                    }
                });
            }, true);
        },
        closeSet: function () {
            console.log("closeSet");
            $("#setHeaderTable").hide();
            $("#setQueryTable").hide();
            $("#setBodyTable").hide();
            $("#openHeaderLi").removeClass("select_activity");
            $("#openQueryLi").removeClass("select_activity");
            $("#openBodyLi").removeClass("select_activity");
        },
        openHeaderTable: function () {
            let t =this;
            console.log("openHeaderTable");
            t.closeSet();
            $("#setHeaderTable").show();
            $("#openHeaderLi").addClass("select_activity");
        },
        openQueryTable: function () {
            let t =this;
            console.log("openQueryTable");
            t.closeSet();
            $("#setQueryTable").show();
            $("#openQueryLi").addClass("select_activity");
        },
        openBodyTable: function () {
            let t =this;
            console.log("openBodyTable");
            t.closeSet();
            $("#setBodyTable").show();
            $("#openBodyLi").addClass("select_activity");
        },
        closeBodyMain: function () {
            $("#bodyJson").hide();
            $("#bodyFromData").hide();
            $("#bodyXwwwFrom").hide();
            $("#bodyXml").hide();
            $("#bodyText").hide();
        },
        openBodyMain: function (type) {
            let t =this;
            t.bodyType = type;
            t.closeBodyMain();
            switch (type) {
                case "json":
                    console.log("json");
                    $("#bodyJson").show();
                    break;
                case "from-data":
                    console.log("from-data");
                    $("#bodyFromData").show();
                    break;
                case "x-www-form-urlencoded":
                    console.log("x-www-form-urlencoded");
                    $("#bodyXwwwFrom").show();
                    break;
                case "xml":
                    console.log("xml");
                    $("#bodyXml").show();
                    break;
                case "plain":
                    console.log("plain");
                    $("#bodyText").show();
                    break;
            }
        },
        closeRse: function () {
            $("#rseDiv").hide();
            $("#rseRpHeader").hide();
            $("#rseHeader").hide();
            $("#rseCookie").hide();
            $("#openRse").removeClass("select_activity");
            $("#openRseRpHeader").removeClass("select_activity");
            $("#openRseHeader").removeClass("select_activity");
            $("#openRseCookie").removeClass("select_activity");
        },
        openRseDiv: function () {
            let t = this;
            t.closeRse();
            $("#rseDiv").show();
            $("#openRse").addClass("select_activity");
        },
        openRseRpHeaderDiv: function () {
            let t = this;
            t.closeRse();
            $("#rseRpHeader").show();
            $("#openRseRpHeader").addClass("select_activity");
        },
        openRseHeaderDiv: function () {
            let t = this;
            t.closeRse();
            $("#rseHeader").show();
            $("#openRseHeader").addClass("select_activity");
        },
        openRseCookieDiv: function () {
            let t = this;
            t.closeRse();
            $("#rseCookie").show();
            $("#openRseCookie").addClass("select_activity");
        },
        openGlobalParamModal: function () {
            let t = this;
            $("#globalParamModal").modal("show");
        },
        openCookieManageModal: function () {
            let t = this;
            $("#cookieManageModal").modal("show");
        },
        openApiNoteModal: function () {
            let t = this;
            $("#apiNoteModal").modal("show");
        },
        openCodeModal: function () {
            let t = this;
            $("#codeModal").modal("show");
        },
        openGotoDirModal: function () {
            let t = this;
            $("#gotoDirModal").modal("show");
        },
        openDirModal: function () {
            let t = this;
            $("#dirModal").modal("show");
        },
        // 把历史请求重新加入标签并打开
        openHistory: function (item) {
            const t = this;
            if (!item || !item.id) return;
            common.AjaxPost("/api/requester/history/open/" + item.id, {}, function (data) {
                if (data.code !== 0) { UI.toast(data.msg || "打开历史请求失败"); return; }
                t.getNowReqList();
                t.getHistory();
            }, function () {
                UI.toast("打开历史请求失败");
            });
        },

        // 发送
        execute: function () {
            let t = this;
            if (t.sending) return;

            const url = (t.param.url || "").trim();
            if (!url) {
                common.ToastShow("请输入请求地址");
                return;
            }
            t.param.url = url;

            t.sending = true;
            common.AjaxPost("/api/requester/execute", t.param, function (data){
                t.sending = false;
                if (data.code === 0 ){
                    t.resp = data.data;
                    t.getNowReqList();
                    t.getHistory();
                } else {
                    common.ToastShow(data.msg || "请求失败");
                }
            }, function () {
                t.sending = false;
                common.ToastShow("请求失败，请检查网络后重试");
            });
        },

        copyResp: function () {
            UI.copy(this.resp.respBody || "");
        },
    },
    computed: {
        historyFiltered: function () {
            const kw = (this.historyKw || "").toLowerCase();
            if (!kw) return this.history.list;
            return this.history.list.filter(function (i) {
                return ((i.name || "") + " " + (i.method || "") + " " + (i.url || "")).toLowerCase().indexOf(kw) !== -1;
            });
        },
    },
    mounted:function(){
    },
});
app.mount('#app');