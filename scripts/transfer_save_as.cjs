// Run only locally reviewed pure JS submissions. This runner is not a security sandbox.
const assert = require("node:assert/strict");
const settle = require(require("node:path").resolve(process.argv[2]));
const base = {path:"草稿.txt",text:"edited",revision:2,dirty:true,pending:1,error:"old"};
const done = {path:"新文件.txt",revision:2,id:1,error:null};
let passed=0;
const cases = [
 ["success", {}, {}, {path:done.path,dirty:false,pending:null,error:null}],
 ["failure", {}, {error:"locked"},{pending:null,error:"locked"}],
 ["edit in flight", {revision:3}, {}, {path:done.path,pending:null,error:null}],
 ["stale", {}, {id:2}, {}],
 ["null", {pending:null}, {id:null}, {}],
 ["zero ID", {pending:0}, {id:0}, {path:done.path,dirty:false,pending:null,error:null}],
 ["stale failure", {pending:2}, {error:"late"}, {}],
 ["duplicate", {pending:null}, {}, {}]
];
for(const [name,s,e,want] of cases){
 const state=Object.freeze({...base,...s});
 try{assert.deepEqual(settle(state,Object.freeze({...done,...e})),{...state,...want});passed++}
 catch(err){console.error(name,err.message);process.exitCode=1}
}
console.log(passed+"/"+cases.length);
