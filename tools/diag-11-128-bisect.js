// autobisect.js??????? 11-128 ????
// ??: node autobisect.js <outBody> <token> <workDir>
const fs=require('fs');
const {execSync}=require('child_process');
const [src,token,wd]=process.argv.slice(2);
function test(content){
  // ?? body?system ????? content
  const o=JSON.parse(fs.readFileSync(src,'utf8'));
  const i=o.messages.findIndex(m=>m.role==='system');
  o.messages[i]={...o.messages[i],content};
  const f=wd+'\\test-'+Date.now()+'.json';
  fs.writeFileSync(f,JSON.stringify(o));
  try{
    const r=execSync(`curl -s -X POST https://copilot.tencent.com/v2/chat/completions -H "Authorization: Bearer ${token}" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -H "User-Agent: WorkBuddy/5.5.4 WorkBuddy/5.5.4 CLI/2.137.1" -H "X-CodeBuddy-Request: 1" -H "Origin: https://www.codebuddy.cn" -H "Referer: https://www.codebuddy.cn/" -H "Accept-Language: zh-CN" -H "X-Requested-With: XMLHttpRequest" -H "X-User-Id: b20df40f-4b61-4f48-a177-72289f91defb" --data-binary "@${f}"`,{timeout:60000}).toString();
    fs.unlinkSync(f);
    return !r.includes('11-128');
  }catch(e){ try{fs.unlinkSync(f)}catch(_){}; return null; } // null=??????
}
function testWithRetry(content,label){
  for(let i=0;i<2;i++){ const r=test(content); if(r!==null){ console.log(label+': '+(r?'PASS':'FAIL')); return r; } }
  console.log(label+': NETERR(??)'); return null;
}
const o=JSON.parse(fs.readFileSync(src,'utf8'));
const sys=o.messages.find(m=>m.role==='system').content;
console.log('sys len:',sys.length);
// ????
testWithRetry(sys,'????');
// ? system ??
testWithRetry('You are a helpful assistant.','?????');
// ??????? [lo,hi) ????"????? FAIL"????? ? ?"??? PASS"??????
// ?????????????? FAIL ????
function findFailing(lo,hi,depth){
  if(hi-lo<200) { console.log(`???? [${lo},${hi}) len=${hi-lo}`); console.log('????:', JSON.stringify(sys.slice(lo,hi).slice(0,400))); return; }
  const mid=Math.floor((lo+hi)/2);
  // ???
  if(testWithRetry(sys.slice(0,mid),`[0,${mid})`)){
    console.log(`[0,${mid}) PASS ? ?????`);
    findFailing(mid,hi,depth+1);
  } else {
    console.log(`[0,${mid}) FAIL ? ?????`);
    findFailing(lo,mid,depth+1);
  }
}
findFailing(0,sys.length,0);
