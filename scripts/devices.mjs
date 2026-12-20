import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync,mkdirSync,rmSync,mkdtempSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {zipSync,unzipSync,strToU8} from 'fflate';
import {notices} from './notices.mjs';

const output='artifacts/device-check';
const tmp=mkdtempSync(join(tmpdir(),'peerfinch-check-build-'));
const sums=[];
const executable=bytes=>[new Uint8Array(bytes),{os:3,attrs:(0o100755<<16)>>>0}];
function binary(os,arch){
 const path=join(tmp,os+'-'+arch+(os==='windows'?'.exe':''));
 const env={...process.env,GOOS:os,GOARCH:arch,CGO_ENABLED:'0'};
 console.log('Building device test',os,arch);
 execFileSync('go',['build','-tags','devicecheck','-trimpath','-buildvcs=false','-ldflags=-s -w -buildid=','-o',path,'.'],{env,cwd:'client',stdio:'inherit'});
 return {data:readFileSync(path),licenses:notices(env)};
}
function pack(name,items){
 const zip=zipSync({...items,
   'START-HERE.txt':strToU8('\uFEFF'+readFileSync('docs/device-check.md','utf8').replaceAll('\n','\r\n')),
   'LICENSE':new Uint8Array(readFileSync('LICENSE'))
 },{level:6,mtime:new Date(2026,0,1,0,0,0)});
 const contents=unzipSync(zip);
 for(const [key,val]of Object.entries(items))if(!Buffer.from(contents[key]).equals(Array.isArray(val)?val[0]:val))throw Error('Bad archive '+key);
 writeFileSync(join(output,name),zip);
 sums.push(createHash('sha256').update(zip).digest('hex')+'  '+name);
 console.log(name,zip.length);
}
mkdirSync(output,{recursive:true});
try{
 const mac=binary('darwin','arm64');
 const macStart='#!/bin/bash\ncd "$(dirname "$0")" || exit 1\nexport PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin"\n./peerfinch-check\nresult=$?\nread -r -p "Press Enter to close." answer\nexit "$result"\n';
 pack('PeerFinch-Mac-Studio.zip',{'Start.command':executable(strToU8(macStart)),'peerfinch-check':executable(mac.data),'THIRD-PARTY.txt':mac.licenses});
 const windows=binary('windows','amd64'),arm=binary('windows','arm64');
 const winStart=['@echo off','setlocal','cd /d "%~dp0" || exit /b 1',
   'set "PF_ARCH=x64"','if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "PF_ARCH=arm64"',
   'if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "PF_ARCH=arm64"',
   '"%~dp0peerfinch-check-%PF_ARCH%.exe"','set "PF_RESULT=%errorlevel%"','pause','exit /b %PF_RESULT%',''].join('\r\n');
 pack('PeerFinch-Windows.zip',{'Start.cmd':strToU8(winStart),'peerfinch-check-x64.exe':windows.data,'peerfinch-check-arm64.exe':arm.data,'THIRD-PARTY-x64.txt':windows.licenses,'THIRD-PARTY-arm64.txt':arm.licenses});
 const linux=binary('linux','amd64');
 pack('PeerFinch-Linux-x64.zip',{'peerfinch-check':executable(linux.data),'THIRD-PARTY.txt':linux.licenses});
 writeFileSync(join(output,'SHA256SUMS'),sums.sort().join('\n')+'\n');
 writeFileSync(join(output,'START-HERE.md'),readFileSync('docs/device-check.md'));
}finally{rmSync(tmp,{force:true,recursive:true})}
