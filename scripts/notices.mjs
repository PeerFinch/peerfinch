import {execFileSync} from 'node:child_process';
import {readFileSync,readdirSync,statSync,existsSync} from 'node:fs';
import {join} from 'node:path';
import {strToU8} from 'fflate';

export function notices(env){
 const templ='{{if and .Module (not .Module.Main)}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}';
 const go=(...args)=>execFileSync('go',args,{env,encoding:'utf8',cwd:'client'}).trim();
 const deps=[...new Set(go('list','-deps','-f',templ,'.').split('\n').filter(Boolean))].sort();
 const files=['Go runtime '+go('env','GOVERSION')+'\n\n'+readFileSync(join(go('env','GOROOT'),'LICENSE'),'utf8')];
 for(const row of deps){
   const [name,tag,...parts]=row.split(' ');
   const dir=parts.join(' ');
   const docs=readdirSync(dir).sort().filter(f=>/^(licen[sc]e|notice|copying|patents)(\.|$)/i.test(f)&&statSync(join(dir,f)).isFile());
   if(!docs.length)throw Error('Missing dependency license for '+name);
   if(existsSync(join(dir,'LICENSES'))&&statSync(join(dir,'LICENSES')).isDirectory()){
    for(const sub of readdirSync(join(dir,'LICENSES')).sort()){
     if(statSync(join(dir,'LICENSES',sub)).isFile())docs.push(join('LICENSES',sub));
    }
   }
   files.push(name+' '+tag+'\n\n'+docs.map(f=>readFileSync(join(dir,f),'utf8')).join('\n'));
 }
 return strToU8(files.join('\n\n--------------------------------------------\n\n'));
}
