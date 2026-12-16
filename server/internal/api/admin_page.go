package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// adminPageHTML 管理后台单页：纯原生 JS、无外部 CDN/资源；数据全部通过现有 admin API（X-Admin-Token 头）获取，页面本身不内嵌任何密钥。
const adminPageHTML = `<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>PersonaAR 管理后台</title>
<style>
body{font-family:system-ui,sans-serif;margin:24px;color:#222}
table{border-collapse:collapse;margin:12px 0}
th,td{border:1px solid #ccc;padding:6px 10px;font-size:14px}
input,button{margin:4px;padding:6px 10px}
#summary{display:flex;gap:16px;margin:16px 0;flex-wrap:wrap}
.card{border:1px solid #ccc;border-radius:8px;padding:12px 18px}
.card b{display:block;font-size:20px}
</style>
</head>
<body>
<h1>PersonaAR 管理后台</h1>
<div><label>管理员 Token <input id="tok" type="password" placeholder="X-Admin-Token"></label>
<button id="saveTok">保存并加载</button> <span id="hint"></span></div>
<section id="summary"></section>
<h2>用户</h2>
<div><input id="q" placeholder="搜索用户名"></div>
<table><thead><tr><th>用户名</th><th>余额(分)</th><th>邀请码</th><th>会员到期</th><th>状态</th><th>操作</th></tr></thead><tbody id="users"></tbody></table>
<h2>生成兑换码</h2>
<div><label>金额(分) <input id="codeAmt" type="number" value="500"></label>
<label>数量 <input id="codeCount" type="number" value="5"></label>
<button id="genCodes">生成</button></div>
<textarea id="codesOut" rows="4" cols="60" readonly></textarea>
<h2>退款</h2>
<div><input id="refundOrderId" placeholder="订单号"><button id="loadOrder">查单</button> <span id="orderInfo"></span></div>
<div><input id="refundAmount" type="number" placeholder="退款金额(分，留空=全额)"><input id="refundReason" placeholder="退款原因"><button id="doRefund">退款</button></div>
<h2>对账</h2>
<div><input id="reconDate" type="date"><button id="loadRecon">查询对账</button></div>
<pre id="reconOut"></pre>
<h2>运营公告</h2>
<div><input id="annTitle" placeholder="标题(≤80字)"><input id="annBody" placeholder="正文(≤2000字)" size="45"><label>开始 <input id="annStart" type="datetime-local"></label><label>结束 <input id="annEnd" type="datetime-local"></label><button id="createAnn">发布公告</button></div>
<table><thead><tr><th>标题</th><th>正文</th><th>开始</th><th>结束</th><th>创建</th><th>操作</th></tr></thead><tbody id="annList"></tbody></table>
<h2>操作审计</h2>
<div><button id="loadAudit">加载最近 100 条审计</button> <span id="actor"></span></div>
<table><thead><tr><th>时间</th><th>操作人</th><th>动作</th><th>目标</th><th>详情</th></tr></thead><tbody id="audit"></tbody></table>
<h2>流水查询</h2>
<div><input id="ledgerUser" placeholder="用户名（留空查全部）"><button id="loadLedger">查询</button></div>
<table><thead><tr><th>时间</th><th>类型</th><th>变动(分)</th><th>余额(分)</th><th>备注</th></tr></thead><tbody id="ledger"></tbody></table>
<script>
function tok(){return document.getElementById("tok").value.trim();}
function api(path, opts){opts=opts||{};var h={"X-Admin-Token":tok()};if(opts.headers){for(var k in opts.headers){h[k]=opts.headers[k];}}opts.headers=h;return fetch(path,opts);}
function hint(msg){document.getElementById("hint").textContent=msg;}
function renderSummary(s){var el=document.getElementById("summary");el.innerHTML="";["用户数:"+s.users,"总余额(分):"+s.total_balance_fen,"已付订单:"+s.paid_orders,"充值总额(分):"+s.revenue_fen,"会员数:"+(s.members_active||0)].forEach(function(t){var d=document.createElement("div");d.className="card";d.textContent=t;el.appendChild(d);});}
var allUsers=[];
function renderUsers(){var q=document.getElementById("q").value.trim().toLowerCase();var tb=document.getElementById("users");tb.innerHTML="";allUsers.filter(function(u){return !q||u.username.toLowerCase().indexOf(q)>=0;}).forEach(function(u){var tr=document.createElement("tr");var banTxt=u.banned?"已封禁":"正常";var vipTxt=u.membership_expires_at?(new Date(u.membership_expires_at).toLocaleString()):"未开通";tr.innerHTML="<td>"+u.username+"</td><td>"+u.balance_fen+"</td><td>"+(u.invite_code||"")+"</td><td>"+vipTxt+"</td><td>"+banTxt+"</td>";var td=document.createElement("td");[["topup","充值"],["balance","设余额"],["membership","开通会员"],[u.banned?"unban":"ban",u.banned?"解封":"封禁"]].forEach(function(b){var btn=document.createElement("button");btn.textContent=b[1];btn.dataset.user=u.username;btn.dataset.act=b[0];btn.dataset.banned=u.banned?"1":"0";td.appendChild(btn);});tr.appendChild(td);tb.appendChild(tr);});}
function loadAll(){hint("加载中...");api("/api/v1/admin/summary").then(function(r){return r.json().then(function(j){return {ok:r.ok,j:j};});}).then(function(x){if(!x.ok){hint("加载失败: "+JSON.stringify(x.j));return;}renderSummary(x.j);return api("/api/v1/admin/users?limit=500");}).then(function(r){if(!r)return null;return r.json();}).then(function(j){if(!j)return;allUsers=j.users||[];renderUsers();loadAnnouncements();hint("已加载 " + allUsers.length + " 个用户");}).catch(function(e){hint("请求失败（Token 未配置或网络错误）");});}
document.getElementById("saveTok").addEventListener("click",function(){localStorage.setItem("admin_token",tok());loadAll();});
document.getElementById("q").addEventListener("input",renderUsers);
document.getElementById("users").addEventListener("click",function(ev){var btn=ev.target;if(btn.tagName!=="BUTTON")return;var user=btn.dataset.user,act=btn.dataset.act;var body=null;if(act==="topup"){var amt=prompt("充值金额(分)");if(!amt)return;body={username:user,amount_fen:parseInt(amt,10)};}else if(act==="balance"){var bal=prompt("设置余额(分)");if(bal===null)return;body={username:user,balance_fen:parseInt(bal,10)};}else if(act==="membership"){var days=prompt("赠送会员天数","30");if(!days)return;body={username:user,days:parseInt(days,10)};}else{body={username:user,banned:act==="ban"};}var path=act==="topup"?"/api/v1/admin/topup":(act==="balance"?"/api/v1/admin/balance":(act==="membership"?"/api/v1/admin/membership":"/api/v1/admin/ban"));api(path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}).then(function(r){if(!r.ok){hint("操作失败: "+r.status);return null;}hint("操作成功");loadAll();});});
document.getElementById("genCodes").addEventListener("click",function(){var body={amount_fen:parseInt(document.getElementById("codeAmt").value,10),count:parseInt(document.getElementById("codeCount").value,10)};api("/api/v1/admin/codes",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}).then(function(r){return r.json();}).then(function(j){document.getElementById("codesOut").value=(j.codes||[]).join("\n");});});
document.getElementById("loadLedger").addEventListener("click",function(){var u=document.getElementById("ledgerUser").value.trim();var path="/api/v1/admin/ledger?limit=100"+(u?"&username="+encodeURIComponent(u):"");api(path).then(function(r){return r.json();}).then(function(j){var tb=document.getElementById("ledger");tb.innerHTML="";(j.entries||[]).forEach(function(e){var tr=document.createElement("tr");tr.innerHTML="<td>"+e.ts+"</td><td>"+e.type+"</td><td>"+e.delta_fen+"</td><td>"+e.balance_after+"</td><td>"+(e.note||"")+"</td>";tb.appendChild(tr);});});});
var currentOrder=null;
document.getElementById("loadOrder").addEventListener("click",function(){var id=document.getElementById("refundOrderId").value.trim();if(!id){hint("请输入订单号");return;}api("/api/v1/admin/orders/"+encodeURIComponent(id)).then(function(r){return r.json().then(function(j){return {ok:r.ok,j:j};});}).then(function(x){if(!x.ok){hint("查单失败: "+JSON.stringify(x.j));currentOrder=null;return;}currentOrder=x.j;document.getElementById("orderInfo").textContent="状态:"+x.j.status+" 金额:"+x.j.amount_fen+" 已退:"+x.j.refunded_fen+" 渠道:"+x.j.provider;});});
document.getElementById("doRefund").addEventListener("click",function(){if(!currentOrder||currentOrder.status!=="paid"){hint("没有可退款的已付订单，请先查单");return;}var amtRaw=document.getElementById("refundAmount").value.trim();var reason=document.getElementById("refundReason").value.trim();if(!confirm("确认对订单 "+currentOrder.id+" 退款?"))return;var body={order_id:currentOrder.id,reason:reason};if(amtRaw!==""){body.amount_fen=parseInt(amtRaw,10);}api("/api/v1/admin/refund",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}).then(function(r){return r.json().then(function(j){return {ok:r.ok,j:j};});}).then(function(x){if(!x.ok){hint("退款失败: "+JSON.stringify(x.j));return;}hint("退款成功: "+JSON.stringify(x.j));document.getElementById("loadOrder").click();loadAll();});});
document.getElementById("loadRecon").addEventListener("click",function(){var d=document.getElementById("reconDate").value;var path="/api/v1/admin/reconciliation"+(d?"?date="+encodeURIComponent(d):"");api(path).then(function(r){return r.json();}).then(function(j){document.getElementById("reconOut").textContent=JSON.stringify(j,null,2);});});
function loadAnnouncements(){api("/api/v1/admin/announcements").then(function(r){return r.json();}).then(function(j){var tb=document.getElementById("annList");tb.innerHTML="";(j.announcements||[]).forEach(function(a){var tr=document.createElement("tr");[a.title,a.body,a.starts_at||"-",a.ends_at||"-",a.created_at,a.created_by||""].forEach(function(v){var td=document.createElement("td");td.textContent=v;tr.appendChild(td);});var td=document.createElement("td");var btn=document.createElement("button");btn.textContent="删除";btn.dataset.id=a.id;td.appendChild(btn);tr.appendChild(td);tb.appendChild(tr);});});}
document.getElementById("annList").addEventListener("click",function(ev){var btn=ev.target;if(btn.tagName!=="BUTTON")return;if(!confirm("确认删除该公告?"))return;api("/api/v1/admin/announcements/"+encodeURIComponent(btn.dataset.id),{method:"DELETE"}).then(function(r){if(!r.ok){hint("删除失败: "+r.status);return;}loadAnnouncements();});});
document.getElementById("createAnn").addEventListener("click",function(){var s=document.getElementById("annStart").value;var e=document.getElementById("annEnd").value;var body={title:document.getElementById("annTitle").value,body:document.getElementById("annBody").value};if(s)body.starts_at=new Date(s).toISOString();if(e)body.ends_at=new Date(e).toISOString();api("/api/v1/admin/announcements",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}).then(function(r){return r.json().then(function(j){return {ok:r.ok,j:j};});}).then(function(x){if(!x.ok){hint("发布失败: "+JSON.stringify(x.j));return;}hint("公告已发布");document.getElementById("annTitle").value="";document.getElementById("annBody").value="";loadAnnouncements();});});
document.getElementById("loadAudit").addEventListener("click",function(){api("/api/v1/admin/audit?limit=100").then(function(r){return r.json();}).then(function(j){var tb=document.getElementById("audit");tb.innerHTML="";(j.entries||[]).forEach(function(e){var tr=document.createElement("tr");[e.ts,e.actor,e.action,e.target||"",e.detail||""].forEach(function(v){var td=document.createElement("td");td.textContent=v;tr.appendChild(td);});tb.appendChild(tr);});});});
api("/api/v1/admin/me").then(function(r){return r.ok?r.json():null;}).then(function(j){if(j&&j.name){document.getElementById("actor").textContent="当前管理员："+j.name;}}).catch(function(){});
document.getElementById("reconDate").value=new Date().toLocaleDateString("sv-SE");
document.getElementById("tok").value=localStorage.getItem("admin_token")||"";
if(tok()){loadAll();}
</script>
</body>
</html>`

func handleAdminPage(c *gin.Context) {
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(adminPageHTML))
}
