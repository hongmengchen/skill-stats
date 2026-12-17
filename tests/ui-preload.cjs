const {contextBridge,ipcRenderer}=require('electron')
const now=new Date().toISOString(),old=new Date(Date.now()-86400000).toISOString()
const rows=[{Skill:'often',Count:5,Last:old,Codex:5,Claude:0,Antigravity:0,Sessions:1},{Skill:'recent',Count:1,Last:now,Codex:1,Claude:0,Antigravity:0,Sessions:1}]
const source='---\nname: demo\n---\n\n# 标题\n\n```sh\nnpm test\n```\n'
contextBridge.exposeInMainWorld('desk',{
 invoke:async(method,...args)=>method==='CopyText'?ipcRenderer.invoke('test-copy',args[0]):({LoadSettings:{Theme:'system'},Scan:{Missing:[],Failed:0,Skipped:0,Sessions:1},GetStats:{Total:6,Days:2,Ranks:rows},GetHistory:[{Agent:'Codex',At:now,Title:'Test session',Project:'Demo',SessionGroup:1}],ResolveSession:'test-session',Preview:{Directory:'C:/fixture/skills/demo',Content:source,Metadata:'name: demo',Rendered:'<h1>标题</h1><pre><code>npm test\n</code></pre><img src="a%20b.png" alt="本地"><img src="https://invalid.example/image.png" onerror="window.bad=true"><script>window.bad=true</script><a href="javascript:alert(1)">链接</a>',Images:{'a b.png':'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+b2xkAAAAASUVORK5CYII='},Truncated:true}}[method]),
 route:(kind,data)=>ipcRenderer.invoke('test-route',kind,data),
 on:()=>()=>{}
})
