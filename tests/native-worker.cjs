const assert = require('node:assert/strict')
const {spawn} = require('node:child_process')
const {once} = require('node:events')
const path = require('node:path')
const {createInterface} = require('node:readline')
const manifest = require('../v2/plugin.json')

function connect(home, env, executable = path.join(home, manifest.entries.service.file)) {
  const worker = spawn(executable, [], {
    env, cwd:home, windowsHide:true, stdio:['pipe','pipe','pipe']
  })
  const pending = new Map()
  let serial = 0
  const closed = once(worker, 'close')
  worker.on('close', () => {
    for (const {reject} of pending.values()) reject(Error('worker stopped'))
    pending.clear()
  })
  createInterface({input:worker.stdout}).on('line', line => {
    const response = JSON.parse(line)
    const {id, value, error} = response
    assert.deepEqual(Object.keys(response).sort(), error ? ['error','id','protocol'] : ['id','protocol','value'])
    assert.equal(response.protocol, 2)
    assert.ok(pending.has(id))
    const job = pending.get(id)
    pending.delete(id)
    if (error) job.reject(Error(error))
    else job.resolve(value)
  })
  function invoke(method,...args) {
    return new Promise((resolve,reject) => {
      const id = String(++serial)
      pending.set(id, {resolve,reject})
      worker.stdin.write(JSON.stringify({protocol:2,id,method,args})+'\n')
    })
  }
  async function stop() {
    worker.stdin.end()
    const timer = setTimeout(()=>worker.kill(),3000)
    try { assert.deepEqual(await closed,[0,null]) }
    finally { clearTimeout(timer) }
  }
  return {invoke,stop}
}

module.exports = { connect }
