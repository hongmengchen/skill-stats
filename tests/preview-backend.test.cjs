const test=require('node:test')
const assert=require('node:assert/strict')
const {EventEmitter}=require('node:events')
const {PassThrough}=require('node:stream')
const child=require('node:child_process')

test('Node adapter accepts legacy and native worker responses',async t=>{
  const worker=new EventEmitter()
  worker.stdin=new PassThrough()
  worker.stdout=new PassThrough()
  t.mock.method(child,'spawn',()=>worker)
  // backend.cjs captures spawn at module load.
  t.after(()=>{delete require.cache[require.resolve('../backend.cjs')]})
  const handlers=new Map()
  const close=await require('../backend.cjs').start({terminal:true,handle:(name,fn)=>handlers.set(name,fn)})
  t.after(()=>{close();worker.stdout.destroy()})
  const query=handlers.get('GetStats')
  for(const legacy of [true,false]){
    for(const message of ['', 'invalid request']){
      const response=query(null,{})
      const {id}=JSON.parse(worker.stdin.read().toString())
      const result=legacy?{ID:id,Value:{Total:3},Error:message}:{id,value:{Total:3},error:message}
      worker.stdout.write(JSON.stringify(result)+'\n')
      if(message)await assert.rejects(response,/invalid request/)
      else assert.deepEqual(await response,{Total:3})
    }
  }
})

test('plugin copies through the authorized host without exposing the clipboard to the worker',async()=>{
  const spawn=child.spawn,stdout=new PassThrough(),fake=new EventEmitter()
  fake.stdout=stdout
  fake.stdin=new PassThrough()
  child.spawn=()=>fake
  try{
    const handlers=new Map()
    const stop=await require('../backend.cjs').start({terminal:true,handle:(name,fn)=>handlers.set(name,fn)})
    const manifest=require('../plugin.json')
    assert.ok(manifest.permissions.includes('copy'))
    assert.ok(manifest.methods.includes('CopyText'))
    const calls=[]
    await handlers.get('CopyText')((action,value)=>calls.push({action,value}),'# 示例\n')
    assert.deepEqual(calls,[{action:'copy',value:'# 示例\n'}])
    assert.throws(()=>handlers.get('CopyText')(()=>{},'x'.repeat(1024*1024+1)),/过大/)
    stop()
  }finally{child.spawn=spawn;stdout.destroy()}
})
