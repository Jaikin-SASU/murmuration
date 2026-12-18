package server

import "net/http"

// The shell is public. Data comes from the existing authenticated endpoints.
func serveDashboard(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	_, _ = w.Write([]byte(dashboard))
}

const dashboard = `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Murmuration · Fleet</title>
<style>
*{box-sizing:border-box}body{margin:0 auto;width:min(94%,1120px);background:#101b22;color:#e3edf3;font:16px/1.5 system-ui}
header,form,section{display:flex;align-items:center;gap:12px;flex-wrap:wrap}
header{margin:42px 0;justify-content:space-between}h1{font-size:30px;letter-spacing:-1px;margin:0}h1 span{color:#7fe6ba}
input,button,article,main{border:1px solid #354953;border-radius:12px;background:#192934;padding:14px;color:inherit}
button{background:#acebcf;color:#14282c;cursor:pointer;font-weight:650}article{flex:1;min-width:145px}
strong{font:500 32px ui-monospace,monospace;display:block;margin-top:8px}article,p{color:#9cbac9}strong{color:#eaf3f7}
main{overflow:auto}table{width:100%;border-collapse:collapse;white-space:nowrap}td,th{text-align:left;padding:14px;border-bottom:1px solid #354953}th{font-size:13px;color:#a6c1cf}td:nth-child(2){color:#8eebc8}td[data-state=active]{color:#ffca91}
</style>
<header><h1><span>///</span> Murmuration</h1>
<form><input aria-label="Bearer token" placeholder="Bearer token" type="password" autocomplete="off"><button>Connect</button></form></header>
<p id="status" role="status">Connect to the local control plane. Leave the token blank only if authentication is disabled.</p>
<section></section>
<h2>Fleet</h2>
<main><table><thead><tr><th>Node</th><th>Presence</th><th>OS</th><th>Accelerator</th><th>Models</th><th>In flight</th><th>Queue</th></tr></thead><tbody></tbody></table></main>
<p>Active workstations are excluded from new requests. Totals cover the lifetime of this server.</p>
<script>
const $=q=>document.querySelector(q)
let session
function cell(tag,text){const el=document.createElement(tag);el.textContent=text;return el}
function clear(){ $('tbody').replaceChildren();$('section').replaceChildren() }
function finish(){
 if(session)session.abort()
 session=null;clear();$('button').textContent='Connect';$('input').hidden=false
 $('#status').textContent='Disconnected'
}
$('form').onsubmit=e=>{
 e.preventDefault()
 if(session)return finish()
 const key=$('input').value.trim()
 $('input').value='';$('input').hidden=true;$('button').textContent='Disconnect'
 const controller=session=new AbortController()
 const signal=controller.signal
 const get=async path=>{
   const r=await fetch(path,{headers:key?{Authorization:'Bearer '+key}:{},cache:'no-store',signal,redirect:'error'})
   if(!r.ok)throw Error('HTTP '+r.status)
   return r
 }
 async function update(){
  if(signal.aborted)return
  try{
   const [nodes,metrics]=await Promise.all([get('/internal/v1/nodes').then(r=>r.json()),get('/metrics').then(r=>r.text())])
   if(signal.aborted)return
   const values=Object.fromEntries(metrics.split('\n').filter(l=>/^murmuration_\w+ /.test(l)).map(l=>l.split(' ')))
   const list=nodes||[]
   clear()
   for(const [name,value] of [['Nodes',list.length],['Requests',values.murmuration_requests_total],['In flight',values.murmuration_inflight_requests],['Failures',values.murmuration_requests_failed_total],['Output tokens',values.murmuration_completion_tokens_total]]){
    const card=cell('article',name);card.append(cell('strong',value??'—'));$('section').append(card)
   }
   for(const node of list){
    const cap=node.capabilities
    const row=cell('tr','')
    for(const v of [node.id,node.presence,cap.os,(cap.gpus||[]).map(g=>g.model||g.vendor).join(', ')||'CPU',(cap.loaded_models||[]).join(', ')||'—',node.inflight_requests,node.queue_depth])row.append(cell('td',v))
    row.children[1].dataset.state=node.presence
    $('tbody').append(row)
   }
   $('#status').textContent='Updated '+new Date().toLocaleTimeString()+' · Refreshes every 3 s'
   setTimeout(update,3000)
  }catch(err){
   if(signal.aborted)return
   finish();$('#status').textContent='Could not load metrics. Check the server and token. '+err.message
  }
 }
 update()
}
</script></html>`
