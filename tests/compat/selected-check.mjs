// Run with node tests/compat/selected-check.mjs. Each test uses a separate project and login.
import {execFileSync} from 'node:child_process'
import {mkdtempSync,realpathSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {fileURLToPath} from 'node:url'
import {selectedClient} from './selected-client.mjs'

const root=realpathSync(mkdtempSync(join(tmpdir(),'selected-check-')))
try {
  const bin=selectedClient(root)
  const env={PATH:process.env.PATH,SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,
    TMPDIR:root,TMP:root,TEMP:root,PEERFINCH_BINARY:bin}
  for (const suite of ['keep-check','../handoff-goal','staged-report']) {
    execFileSync(process.execPath,[fileURLToPath(new URL(suite+'.mjs',import.meta.url)),bin],
      {env,stdio:'inherit',windowsHide:true})
  }
} finally {
  rmSync(root,{recursive:true,force:true,maxRetries:6,retryDelay:180})
}
