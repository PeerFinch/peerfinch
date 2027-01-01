// Reuse one executable across independent owner, reviewer and checkout tests.
import {execFileSync} from 'node:child_process'
import {mkdirSync} from 'node:fs'
import {homedir} from 'node:os'
import {delimiter,join,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'

export function selectedClient(root) {
  if(process.env.PEERFINCH_BINARY) return resolve(process.env.PEERFINCH_BINARY)
  const build=join(root,'build')
  mkdirSync(build,{mode:0o700})
  const bin=join(root,process.platform==='win32'?'client.exe':'client')
  const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go')
  const env={
    HOME:build,USERPROFILE:build,APPDATA:build,LOCALAPPDATA:build,
    XDG_CONFIG_HOME:build,XDG_DATA_HOME:build,XDG_CACHE_HOME:build,TEMP:build,TMP:build,TMPDIR:build,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:process.env.PATH,
    GOROOT:process.env.GOROOT,GOCACHE:process.env.GOCACHE,
    GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
    GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'
  }
  try {
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
      cwd:fileURLToPath(new URL('../../client/',import.meta.url)),env,stdio:'pipe',windowsHide:true})
  } catch {
    throw Error('Offline build failed. Supply PEERFINCH_BINARY.')
  }
  return bin
}
