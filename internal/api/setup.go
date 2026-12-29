package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	configpkg "github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/setup"
)

func (s *Server) handleSetupDoctor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	workspace := ""
	if s.workspace != nil {
		workspace = s.workspace.Root()
	}
	config := os.Getenv("GOFLOW_CONFIG_PATH")
	report := setup.Detect(workspace, config)
	confirmed := false
	if s.workspace != nil {
		confirmed = s.workspace.Confirmed()
	}
	writeJSON(w, map[string]any{"workspace": report.Workspace, "workspace_confirmed": confirmed, "config": report.Config, "checks": report.Checks, "missing": report.Missing, "setup_complete": !setup.NeedsSetup(report)})
}

func (s *Server) handleSetupSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload map[string]string
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	root := ""
	if s.workspace != nil {
		root = s.workspace.Root()
	}
	config := os.Getenv("GOFLOW_CONFIG_PATH")
	if key := strings.TrimSpace(payload["provider_key"]); key != "" {
		if err := setup.SaveProviderKey(root, config, key); err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		delete(payload, "provider_key")
	}
	path := filepath.Join(root, ".goflow", "setup.json")
	if len(payload) > 0 {
		if err := setup.Save(path, payload); err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		setup.Apply(payload)
		if baseURL := strings.TrimSpace(payload["provider_base_url"]); baseURL != "" || strings.TrimSpace(payload["provider_model"]) != "" {
			// The setup page and Settings page must describe the same provider.
			// setup.json is a workspace override, while Settings reads the
			// primary provider resource; persist the effective values there too.
			doc, ok := s.providerResourceByName("primary")
			if !ok {
				doc = providerResourceDocument{ID: "primary", Provider: "openai-compatible", WireAPI: "chat_completions", APIKey: "secret://providers/primary/api_key"}
			}
			if baseURL != "" {
				doc.BaseURL = baseURL
			}
			if model := strings.TrimSpace(payload["provider_model"]); model != "" {
				doc.Model = model
			}
			if _, err := s.saveProviderResource("primary", doc); err != nil {
				writeJSON(w, map[string]string{"error": "persist provider resource: " + err.Error()})
				return
			}
		}
	}
	reloaded := false
	if s != nil && s.runtime != nil {
		if cfg, err := configpkg.LoadForWorkspace(s.runtime.ConfigPath(), root); err == nil {
			if err := s.runtime.ReloadProviders(cfg); err == nil {
				reloaded = true
			}
		}
	}
	writeJSON(w, map[string]any{"status": "ok", "path": path, "setup_complete": setup.QuickSetupComplete(root, config), "reloaded": reloaded, "note": "Provider changes are applied immediately; tool path changes take effect for new MCP processes"})
}

const setupPage = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>GoFlow · 环境设置</title>
<style>
:root{--bg:#f7f7f8;--panel:#fff;--panel-2:#f7f7f8;--ink:#202123;--muted:#6f7075;--line:#e3e3e5;--line-strong:#c9c9cd;--accent:#202123;--ok:#167a5b;--warn:#a15c07;--danger:#b42318;--radius:8px}
*{box-sizing:border-box}
html{scroll-behavior:smooth}
body{margin:0;background:var(--bg);font-family:system-ui,-apple-system,"Segoe UI",Roboto,"Microsoft YaHei",Arial,sans-serif;color:var(--ink);font-size:14px;line-height:1.5;-webkit-font-smoothing:antialiased}
button,input,select{font:inherit}
.top{position:sticky;top:0;z-index:20;background:rgba(255,255,255,.96);border-bottom:1px solid var(--line);backdrop-filter:saturate(180%) blur(8px)}
.top-inner{max-width:1180px;margin:0 auto;padding:0 24px;min-height:56px;display:flex;align-items:center;gap:12px}
.brand{display:flex;align-items:center;gap:9px;font-weight:650;font-size:15px;letter-spacing:-.01em;color:var(--ink)}
.brand-mark{width:28px;height:28px;border-radius:7px;background:var(--ink);color:#fff;display:grid;place-items:center;font-weight:700;font-size:15px;line-height:1}
.top-divider{width:1px;height:18px;background:var(--line);margin:0 4px}
.crumb{color:var(--muted);font-size:13px}
.status-pill{margin-left:auto;display:inline-flex;align-items:center;gap:6px;padding:4px 10px;border:1px solid var(--line);border-radius:999px;background:var(--panel);color:var(--muted);font-size:12px;font-weight:600;white-space:nowrap}
.status-pill .dot{width:6px;height:6px;border-radius:50%;background:#9ca3af}
.status-pill.ready{color:var(--ok);border-color:#cde5dc;background:#f6faf8}
.status-pill.ready .dot{background:var(--ok)}
.status-pill.pending{color:var(--warn);border-color:#eadfce;background:#fdfaf5}
.status-pill.pending .dot{background:#c27a17}
.page{max-width:1180px;margin:0 auto;padding:32px 24px 56px;display:grid;grid-template-columns:200px minmax(0,1fr);gap:40px;align-items:start}
.side{position:sticky;top:88px}
.side-label{font-size:12px;font-weight:600;color:var(--muted);margin-bottom:10px;padding:0 10px}
.steps{display:flex;flex-direction:column;gap:2px}
.steps a{display:flex;align-items:center;gap:9px;padding:8px 10px;border-radius:6px;color:var(--muted);text-decoration:none;font-size:13px}
.steps a:hover{background:#ececee;color:var(--ink)}
.steps a:first-child{background:#ececee;color:var(--ink);font-weight:550}
.steps b{font-weight:600;font-size:11px;color:#9a9aa0;font-variant-numeric:tabular-nums}
.side-note{margin:18px 10px 0;padding-top:14px;border-top:1px solid var(--line);font-size:12px;line-height:1.65;color:var(--muted)}
main{min-width:0;max-width:860px}
.page-head{padding:0 0 22px}
.page-head h1{margin:0 0 6px;font-size:22px;line-height:1.3;font-weight:650;letter-spacing:-.02em;color:var(--ink)}
.page-head p{margin:0;color:var(--muted);font-size:13px;max-width:680px}
.card{background:var(--panel);border:1px solid var(--line);border-radius:var(--radius);padding:22px 24px;margin-bottom:16px;scroll-margin-top:80px}
.card-head{display:flex;align-items:flex-start;gap:12px;margin-bottom:18px}
.step-no{flex:none;min-width:26px;height:22px;padding:0 6px;border:1px solid var(--line);border-radius:5px;display:inline-flex;align-items:center;justify-content:center;color:var(--muted);font-size:11px;font-weight:600;font-variant-numeric:tabular-nums;margin-top:1px}
.card h2{margin:0 0 3px;font-size:15px;line-height:1.4;font-weight:650;color:var(--ink)}
.hint{margin:0;font-size:13px;color:var(--muted);line-height:1.6}
.link{color:var(--ink);font-weight:550;text-decoration:underline;text-decoration-color:var(--line-strong);text-underline-offset:3px}
.link:hover{text-decoration-color:var(--ink)}
.provider-fields{display:grid;grid-template-columns:minmax(0,.75fr) minmax(0,1.25fr);gap:16px}
.provider-fields label{display:flex;flex-direction:column;gap:6px;font-size:12px;font-weight:550;color:#4b4c50}
.provider-fields label:last-child{grid-column:1/-1}
input,select{width:100%;height:38px;padding:0 11px;border:1px solid var(--line-strong);border-radius:6px;background:var(--panel);color:var(--ink);font-size:13px;font-weight:400;outline:none;transition:border-color .15s,box-shadow .15s}
input::placeholder{color:#9a9aa0}
input:hover,select:hover{border-color:#a9a9ae}
input:focus,select:focus{border-color:var(--ink);box-shadow:0 0 0 3px rgba(32,33,35,.10)}
select{padding-right:28px}
.keyrow{display:flex;gap:8px;align-items:center}
.keyrow input{flex:1;min-width:0}
button{display:inline-flex;align-items:center;justify-content:center;height:38px;padding:0 15px;border:1px solid var(--line-strong);border-radius:6px;background:var(--panel);color:var(--ink);font-size:13px;font-weight:550;white-space:nowrap;cursor:pointer;transition:background .15s,border-color .15s,color .15s}
button:hover{background:#f3f3f4;border-color:#a9a9ae}
button:focus-visible{outline:none;box-shadow:0 0 0 3px rgba(32,33,35,.14)}
button:disabled{opacity:.55;cursor:wait}
#fetchModels{flex:none;font-size:12px;padding:0 13px}
button.primary,#finish{background:var(--ink);border-color:var(--ink);color:#fff}
button.primary:hover,#finish:hover{background:#111;border-color:#111}
.msg{font-size:12.5px;line-height:1.5;color:var(--ok);margin-top:12px;min-height:18px}
.msg.err{color:var(--danger)}
.grid{display:grid;grid-template-columns:170px 76px minmax(0,1fr);gap:10px 14px;align-items:center;padding:12px 0;border-top:1px solid var(--line)}
.grid:first-of-type{border-top:0;padding-top:0}
.name{font-size:13px;font-weight:550;overflow-wrap:anywhere}
.desc{grid-column:1/-1;font-size:12px;color:var(--muted);line-height:1.5;margin-top:-4px}
.status{display:inline-flex;align-items:center;justify-content:center;width:fit-content;min-width:42px;padding:2px 7px;border:1px solid var(--line);border-radius:4px;font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:.02em;color:var(--muted);background:var(--panel-2)}
.status.ok{color:var(--ok);border-color:#cde5dc;background:#f6faf8}
.status.missing,.status.warning{color:var(--warn);border-color:#eadfce;background:#fdfaf5}
.grid input,.grid select{height:34px;font-size:12.5px}
.grid > div:nth-child(3){display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:8px}
.workspace-current{display:flex;align-items:center;gap:10px;flex-wrap:wrap;padding:12px 14px;border:1px solid var(--line);border-radius:6px;background:var(--panel-2);font-size:12.5px;color:var(--muted)}
.workspace-current code{font-family:ui-monospace,SFMono-Regular,Consolas,"Liberation Mono",monospace;font-size:12px;color:var(--ink);overflow-wrap:anywhere}
.workspace-current .badge{display:inline-flex;align-items:center;padding:2px 8px;border:1px solid var(--line);border-radius:4px;background:var(--panel);font-size:11px;font-weight:600;color:var(--muted)}
.actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-top:18px;padding-top:16px;border-top:1px solid var(--line)}
.actions #save{margin-right:auto}
.foot{color:#9a9aa0;font-size:12px;padding-top:4px}
@media(max-width:900px){.page{grid-template-columns:1fr;gap:22px;padding-top:24px}.side{position:static}.side-note{display:none}.steps{flex-direction:row;flex-wrap:wrap;gap:4px}.steps a:first-child{background:#ececee}.provider-fields{grid-template-columns:1fr}.provider-fields label:last-child{grid-column:auto}}
@media(max-width:620px){.top-inner{padding:0 16px}.page{padding:20px 14px 40px}.card{padding:18px 16px}.grid{grid-template-columns:1fr auto}.grid > div:nth-child(3){grid-column:1/-1;grid-template-columns:1fr}.desc{grid-column:1/-1}.actions #save{margin-right:0}.actions button{flex:1 1 auto}.crumb{display:none}}
</style></head><body>
<header class="top"><div class="top-inner"><div class="brand"><span class="brand-mark">G</span><span>GoFlow</span></div><span class="top-divider"></span><span class="crumb">环境设置</span><div id="badge" class="status-pill pending"><span class="dot"></span><span id="badgeText">检测中</span></div></div></header>
<div class="page">
<aside class="side"><div class="side-label">首次配置</div><nav class="steps" aria-label="配置步骤"><a href="#provider"><b>01</b>模型供应商</a><a href="#tools"><b>02</b>工具与环境</a><a href="#workspace"><b>03</b>工作区</a></nav><p class="side-note">模型连接保存后立即生效。工具路径的修改将在 GoFlow 下次启动时生效。</p></aside>
<main>
<div class="page-head"><h1>运行环境与模型设置</h1><p>配置模型连接、本机工具与工作区。GoFlow 会先检测当前环境，你只需要补充缺失项；这些设置之后都可以在控制台里调整。</p></div>
<section id="provider" class="card"><div class="card-head"><span class="step-no">01</span><div><h2>模型供应商</h2><p class="hint">填写 Base URL 与 API Key 后会自动获取可用模型。Key 只保存在本机，不会显示在页面上。</p></div></div>
<div class="provider-fields">
<label>供应商<select id="providerPreset"></select></label>
<label>Base URL<input id="providerBase" type="url" placeholder="https://api.example.com/v1" autocomplete="off"></label>
<label>模型<input id="providerModel" type="text" list="providerModelList" placeholder="输入或获取模型" autocomplete="off"><datalist id="providerModelList"></datalist></label>
<label>API Key<div class="keyrow"><input id="providerKey" type="password" autocomplete="off" placeholder="粘贴模型 API Key"><button id="fetchModels" type="button">获取模型</button></div></label>
</div><div id="keyMsg" class="msg"></div></section>
<section id="tools" class="card"><div class="card-head"><span class="step-no">02</span><div><h2>工具与环境</h2><p class="hint">以下是本机检测结果。可以选择候选路径或手动输入；工具路径保存后在 GoFlow 下次启动时生效。</p></div></div><div id="rows"></div></section>
<section id="workspace" class="card"><div class="card-head"><span class="step-no">03</span><div><h2>工作区</h2><p class="hint">工作区是任务可以读取、写入和执行命令的目录。发布任务前需要确认；之后可以在 <a class="link" href="/console#workspace">工作区设置</a> 中切换或取消授权。</p></div></div><div class="workspace-current"><span>当前工作区</span><code id="workspacePath">检测中…</code><span id="workspaceState" class="badge"></span></div><div class="actions"><button id="save" type="button">保存全部配置</button><button id="confirmWorkspace" type="button">确认当前工作区</button><button id="finish" type="button" class="primary">保存并进入运行页面</button></div><div id="msg" class="msg"></div></section>
<div class="foot">GoFlow · 本地运行环境</div>
</main>
</div>
<script>
const selections={};
let hasStoredKey=false;
let modelFetchTimer=0;
let modelFetchSeq=0;
const presets=[
 {id:'deepseek',label:'DeepSeek',base:'https://api.deepseek.com/v1',model:'deepseek-chat'},
 {id:'openai',label:'OpenAI',base:'https://api.openai.com/v1',model:'gpt-4o-mini'},
 {id:'moonshot',label:'Moonshot',base:'https://api.moonshot.cn/v1',model:'moonshot-v1-8k'},
 {id:'qwen',label:'通义千问',base:'https://dashscope.aliyuncs.com/compatible-mode/v1',model:'qwen-plus'},
 {id:'zhipu',label:'智谱 GLM',base:'https://open.bigmodel.cn/api/paas/v4',model:'glm-4-flash'},
 {id:'groq',label:'Groq',base:'https://api.groq.com/openai/v1',model:'llama-3.3-70b-versatile'},
 {id:'ollama',label:'Ollama 本地',base:'http://127.0.0.1:11434/v1',model:'llama3.1'},
 {id:'custom',label:'其他 / 自定义',base:'',model:''}
];
function esc(v){return String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
function $(id){return document.getElementById(id)}
function badge(ok){const b=$('badgeText');b.textContent=ok?'配置完成':'需要配置';$('badge').className='status-pill '+(ok?'ready':'pending')}
function initPresets(){const s=$('providerPreset');s.innerHTML=presets.map(p=>'<option value="'+p.id+'">'+esc(p.label)+'</option>').join('');s.value='deepseek';s.onchange=()=>{const p=presets.find(x=>x.id===s.value);if(p&&p.id!=='custom'){$('providerBase').value=p.base;$('providerModel').value=p.model}scheduleModelFetch(100)}}
async function load(){
 const d=await (await fetch('/api/setup/doctor')).json(); badge(d.setup_complete);
 $('workspacePath').textContent=d.workspace||'未设置';
 $('workspaceState').textContent=d.workspace_confirmed?'已确认':'未确认';
 $('workspaceState').style.color=d.workspace_confirmed?'#047857':'#9a3412';
 const rows=$('rows'); rows.innerHTML='';
 for(const c of d.checks){
  if(c.name==='provider_key') hasStoredKey=c.status==='ok';
  const div=document.createElement('div'); div.className='grid';
  const cands=(c.candidates||[]).map(p=>'<option value="'+esc(p)+'">'+esc(p)+'</option>').join('');
  div.innerHTML='<div class="name">'+esc(c.name)+'</div><div class="status '+(c.status==='ok'?'ok':'missing')+'">'+esc(c.status)+'</div>'+
   '<div><select data-name="'+esc(c.name)+'"><option value="">自动 / 当前</option>'+cands+'</select><input data-input="'+esc(c.name)+'" placeholder="手动输入路径" value="'+esc(c.path||'')+'"></div>'+
   (c.suggestion?'<div class="desc">'+esc(c.suggestion)+'</div>':'');
  rows.appendChild(div);
  div.querySelector('select').onchange=e=>{if(e.target.value)selections[c.name]=e.target.value};
  div.querySelector('input').onchange=e=>{if(e.target.value)selections[c.name]=e.target.value};
 }
 if(hasStoredKey)$('providerKey').placeholder='已保存本机密钥，留空保持不变';
 try{const r=await (await fetch('/api/runtime')).json();const p=(r.providers||[]).find(x=>x.id==='primary');if(p){$('providerBase').value=p.base_url||'';$('providerModel').value=p.model||'';const hit=presets.find(x=>x.base===p.base_url);$('providerPreset').value=hit?hit.id:'custom';}}catch(e){}
 if(hasStoredKey) scheduleModelFetch(80);
}
function setModelMessage(text,error){const el=$('keyMsg');el.className='msg'+(error?' err':'');el.textContent=text}
function scheduleModelFetch(delay){clearTimeout(modelFetchTimer);const wait=(delay===undefined?650:delay);modelFetchTimer=setTimeout(()=>{fetchModels(true)},wait)}
async function fetchModels(silent){
 silent=silent===true;
 const base=$('providerBase').value.trim();const key=$('providerKey').value.trim();
 if(!base||(!key&&!hasStoredKey)){if(!silent)setModelMessage('请先填写 Base URL 和 API Key。',true);return []}
 const seq=++modelFetchSeq;const btn=$('fetchModels');btn.disabled=true;
 if(!silent)setModelMessage('正在获取模型列表…',false);
 try{
  const doc={id:'primary',provider:'openai-compatible',base_url:base,wire_api:'chat_completions',api_key:key};
  const r=await fetch('/api/resources/providers/primary/models',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(doc)});
  const d=await r.json();
  if(seq!==modelFetchSeq)return [];
  if(!r.ok||d.valid===false||d.status==='error')throw new Error(d.message||d.error||'获取模型失败');
  const ids=(d.models||[]).map(m=>String(typeof m==='string'?m:(m.id||m.name||'')).trim()).filter(Boolean);
  const dl=$('providerModelList');dl.innerHTML=ids.map(id=>'<option value="'+esc(id)+'"></option>').join('');
  const current=$('providerModel').value.trim();
  if(ids.length&&(!current||ids.indexOf(current)<0))$('providerModel').value=ids[0];
  if(!ids.length){if(!silent)setModelMessage('供应商没有返回可用模型。',true);return []}
  setModelMessage('已获取 '+ids.length+' 个模型：'+ids.join('、'),false);
  return ids;
 }catch(e){if(!silent)setModelMessage('获取模型失败: '+(e&&e.message?e.message:String(e)),true);return []}
 finally{if(seq===modelFetchSeq)btn.disabled=false}
}
async function waitReady(){for(let i=0;i<15;i++){await new Promise(r=>setTimeout(r,600));try{const d=await (await fetch('/api/runtime')).json();if(d.setup&&d.setup.model_ready)return true}catch(e){}}return false}
async function saveAll(options){
 options=options||{};const redirect=options.redirect===true;
 const key=$('providerKey').value.trim();let base=$('providerBase').value.trim();let model=$('providerModel').value.trim();
 if(!key&&!hasStoredKey){setModelMessage('请输入 API Key',true);return}
 if(!base||!model){if(base&&!model)await fetchModels(true);base=$('providerBase').value.trim();model=$('providerModel').value.trim()}
 if(!base||!model){setModelMessage('请选择供应商或填写 Base URL 与模型',true);return}
 const payload={...selections,provider_base_url:base,provider_model:model};
 if(key)payload.provider_key=key;
 setModelMessage('正在保存并应用模型配置…',false);
 try{
  const r=await fetch('/api/setup/save',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(payload)});const d=await r.json();
  if(d.error){setModelMessage('保存失败: '+d.error,true);return}
  hasStoredKey=true;setModelMessage('全部配置已保存，正在立即应用…',false);
  const ready=await waitReady();const el=$('msg');el.className='msg'+(ready?'':' err');
  el.textContent=ready?'全部配置已保存并立即生效，无需重启 GoFlow。':'配置已保存，正在等待运行时就绪。';
  $('keyMsg').className='msg';$('keyMsg').textContent='模型配置已保存并生效。';
  if(redirect){location.href='/console'}else{$('providerKey').value='';await load()}
 }catch(e){setModelMessage('保存失败: '+(e&&e.message?e.message:String(e)),true)}
}
['providerBase','providerKey'].forEach(id=>$(id).addEventListener('input',()=>scheduleModelFetch()));
$('fetchModels').onclick=()=>fetchModels(false);
$('confirmWorkspace').onclick=async()=>{const r=await fetch('/api/workspace/confirm',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});const d=await r.json();const el=$('msg');el.className='msg'+(d.error?' err':'');el.textContent=d.error?('确认失败: '+d.error):'工作区已确认，可以发布任务。';$('workspaceState').textContent=d.error?'未确认':'已确认';$('workspaceState').style.color=d.error?'#9a3412':'#047857'};
$('finish').onclick=()=>saveAll({redirect:true});
$('save').onclick=()=>saveAll({redirect:false});
initPresets();load();
</script></body></html>`

func (s *Server) handleSetupPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(setupPage))
}
