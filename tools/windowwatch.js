// windowwatch.js?11-128 ?????????????????????
// ??: node windowwatch.js <outBody??> <workDir>  ?Ctrl+C ???
const fs=require('fs');
const {execSync}=require('child_process');
const [src,wd]=process.argv.slice(2);
const token=fs.readFileSync(process.env.TEMP+'\\at.txt','utf8').trim();
let round=0;
console.log('?????? 60s ????...');

function curl(content){
  const o=JSON.parse(fs.readFileSync(src,'utf8'));
  const i=o.messages.findIndex(m=>m.role==='system');
  o.messages[i]={...o.messages[i],content};
  const f=wd+'\\watch-'+Date.now()+'.json';
  fs.writeFileSync(f,JSON.stringify(o));
  try{
    const r=execSync(`curl -s -X POST https://copilot.tencent.com/v2/chat/completions -H "Authorization: Bearer ${token}" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -H "User-Agent: WorkBuddy/5.5.4 WorkBuddy/5.5.4 CLI/2.137.1" -H "X-CodeBuddy-Request: 1" -H "Origin: https://www.codebuddy.cn" -H "Referer: https://www.codebuddy.cn/" -H "Accept-Language: zh-CN" -H "X-Requested-With: XMLHttpRequest" -H "X-User-Id: b20df40f-4b61-4f48-a177-72289f91defb" --data-binary "@${f}"`,{timeout:60000}).toString();
    fs.unlinkSync(f);
    return r;
  }catch(e){ try{fs.unlinkSync(f)}catch(_){}; return ''; }
}

const o=JSON.parse(fs.readFileSync(src,'utf8'));
const sys=o.messages.find(m=>m.role==='system').content;

function bisect(lo,hi,depth){
  if(hi-lo<150){ console.log(`? ?????? [${lo},${hi}) len=${hi-lo}`); fs.writeFileSync(wd+'\\bisect-result.txt', `??[${lo},${hi})\n??:\n`+sys.slice(lo,hi)); console.log('???? bisect-result.txt'); process.exit(0); }
  const mid=Math.floor((lo+hi)/2);
  const r=curl(sys.slice(0,mid));
  console.log(`[${round}] ?? [0,${mid}): ${r.includes('11-128')?'FAIL':'PASS'}`);
  if(r.includes('11-128')) bisect(lo,mid,depth+1);
  else {
    // ???? ? ??????? [mid,hi)
    const r2=curl(sys.slice(mid,hi));
    console.log(`[${round}] ?? [${mid},${hi}): ${r2.includes('11-128')?'FAIL':'PASS'}`);
    if(r2.includes('11-128')) bisect(mid,hi,depth+1);
    else { console.log('????? ? ???????? [mid,hi)+?????'); bisect(mid,hi,depth+1); }
  }
}

setInterval(()=>{
  round++;
  const r=curl(sys);
  const blocked=r.includes('11-128');
  console.log(`[${round}] ${new Date().toLocaleTimeString('zh-CN')} ????: ${blocked?'? ???? ? ????':'pass'}`);
  if(blocked){ bisect(0,sys.length,0); }
}, 60000);
