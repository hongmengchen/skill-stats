const {contextBridge,ipcRenderer}=require('electron')
const now=new Date().toISOString(),old=new Date(Date.now()-86400000).toISOString()
const rows=[{Skill:'often',Count:5,Last:old,Codex:5,Claude:0,Antigravity:0,Sessions:1},{Skill:'recent',Count:1,Last:now,Codex:1,Claude:0,Antigravity:0,Sessions:1}]
contextBridge.exposeInMainWorld('desk',{
 invoke:async(method)=>({LoadSettings:{Theme:'system'},Scan:{Missing:[],Failed:0,Skipped:0,Sessions:1},GetStats:{Total:6,Days:2,Ranks:rows},GetHistory:[{Agent:'Codex',At:now,Title:'Test session',Project:'Demo',SessionGroup:1}],ResolveSession:'test-session'}[method]),
 route:(kind,data)=>ipcRenderer.invoke('test-route',kind,data),
 on:()=>()=>{}
})
