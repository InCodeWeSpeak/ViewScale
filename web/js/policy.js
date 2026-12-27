/* The policy section of the console. */


// A body without the fields nobody filled in.
const defined=o=>Object.fromEntries(Object.entries(o).filter(([,v])=>v!==undefined));
// A new Policy starts as the app server's own column defaults do, so what is shown
// before anything is changed is what is made.
const blankPolicy=()=>({id:NEW_ID('policy'),name:'',desc:'',
  connect:'allow',commands:'prompt',view:'prompt',control:'prompt',files:'prompt',elevate:'prompt',jumpServer:'disabled',
  agentConnect:'allow',agentCommands:'prompt',agentView:'prompt',agentControl:'disabled',agentFiles:'disabled',agentElevate:'disabled'});

// Every setting a Policy holds, for each audience and for the Device itself:
// the record's key, the field the app server takes, and its label. Jump Server
// is the Device's, on Details: whether Jump Devices can be added through it.
const POLICY_LEVELS={
  person:[
    ['connect','person_connect','Connect'],
    ['commands','person_commands','Commands'],
    ['view','person_screen_view','Screen View'],
    ['control','person_screen_control','Screen Control'],
    ['files','person_files','Files'],
    ['elevate','person_elevate','Elevate'],
  ],
  agent:[
    ['agentConnect','agent_connect','Connect'],
    ['agentCommands','agent_commands','Commands'],
    ['agentView','agent_screen_view','Screen View'],
    ['agentControl','agent_screen_control','Screen Control'],
    ['agentFiles','agent_files','Files'],
    ['agentElevate','agent_elevate','Elevate'],
  ],
  device:[
    ['jumpServer','jump_server','Jump Server'],
  ],
};
const ALL_LEVELS=[...POLICY_LEVELS.person,...POLICY_LEVELS.agent,...POLICY_LEVELS.device];

// How many of a Policy's settings stand at each level, all of them together.
function levelCounts(p){
  const n={disabled:0,prompt:0,allow:0};
  for(const [key] of ALL_LEVELS)n[p[key] in n?p[key]:'disabled']++;
  return n;
}

S.policy=()=>listPage({view:'policy',total:TOTALS.policies,
  add:can.admin()&&{to:'policy/new',label:'Add a policy'},
  cols:[sortTh('policy','name','Name'),'Settings'],
  rows:POLICIES.map(p=>{
    const n=levelCounts(p);
    return `<tr class="link" onclick="${open(p.id)}">
        <td><div class="row">${esc(p.name)}</div><span class="sub">${esc(p.desc)}</span></td>
        <td>${n.allow?b(n.allow+' allow','ok'):''} ${n.prompt?b(n.prompt+' prompt','warn'):''} ${n.disabled?b(n.disabled+' disabled','bad'):''}</td></tr>`;
  })});

F.policy=id=>{
  // The same tabs a Policy is read on, minus the one that lists what uses it:
  // nothing uses a Policy that does not exist yet.
  if(id==='new'){
    if(!can.admin())return'';
    const p=forming(blankPolicy());
    const body=[
      policyDetails(p),controlTab(p),agentTab(p),
    ][Math.min(TAB,2)];
    return modal({title:'New Policy',tabs:['Details','People','Agents'],body,
      save:'Create',onsave:'createPolicy()'});
  }
  const p=forming(P(id)); if(!p)return'';
  // Asked for on the tab that shows them, narrowed to this Policy.
  if(TAB===3)someDevices('policy:'+p.id,{policy_id:p.id});
  const body=[
    policyDetails(p),
    controlTab(p),
    agentTab(p),
    someTable('policy:'+p.id,used=>used.length
      ?table(['Device','Runs As','Status'],used.map(n=>`<tr class="link" onclick="${go('devices/'+n.id)}"><td>${esc(n.name)}</td><td>${acct(n)}</td><td>${statusB(n)}</td></tr>`).join(''))
      :stateLine('empty'))
  ][Math.min(TAB,3)];
  return modal({title:esc(p.name),readOnly:!can.admin(),
    tabs:['Details','People','Agents','Devices'],body,
    onsave:call('savePolicy',p.id),
    danger:btn('Delete','d',call('deletePolicy',p.id),'','Delete this policy'),
    // Every tab but the Devices list is a draft, sent by Save.
    save:TAB>=3?null:'Save'});
};


// Every setting takes the same three levels. Disabled refuses, Prompt asks the
// person at the computer, Allow goes ahead.
const LEVELS=[
  ['disabled','Disabled',''],
  ['prompt','Prompt','Asked at the computer.'],
  ['allow','Allow',''],
];
const RANK={disabled:0,prompt:1,allow:2};
// Elevate's Prompt is Windows' own question at the computer, and its Allow
// adds an administrator's name and password from the viewer.
const ELEVATE_LEVELS=[
  ['disabled','Disabled',''],
  ['prompt','Prompt','Windows asks at the computer.'],
  ['allow','Allow',''],
];
// Jump Server is disabled or allow: it is the Device's, and a Jump Server is
// usually a box nobody sits at to answer.
const JUMP_LEVELS=[
  ['disabled','Disabled',''],
  ['allow','Allow',''],
];

// A hint only where the option name does not already say it. An option ranked
// above most is shown and cannot be picked.
const levelPick=(id,now,field,label,options,most='allow')=>{
  const how=(options.find(o=>o[0]===now)||options[0])[2];
  return `<label class="pick">
  <span>${label}</span>
  ${how?`<span class="hint">${how}</span>`:''}
  <select onchange="levelChanged(${literal(id)},${literal(field)},this.value)">${options.map(([value,words])=>
    `<option value="${esc(value)}" ${value===now?'selected':''} ${RANK[value]>RANK[most]?'disabled':''}>${esc(words)}</option>`).join('')}</select></label>`;
};

// Screen Control never stands above Screen View, as the app server refuses it:
// lowering View lowers Control with it, in the same draft.
function levelChanged(id,field,value){
  const d=draftFor(id);
  d[field]=value;
  const side=field.startsWith('agent_')?'agent':'person';
  if(field===side+'_screen_view'){
    const rec=FORM_REC&&FORM_REC.id===id?FORM_REC:(P(id)||{});
    const control=side+'_screen_control';
    const now=d[control]===undefined?rec[side==='agent'?'agentControl':'control']:d[control];
    if(RANK[now]>RANK[value])d[control]=value;
  }
  render();
}

const policyDetails=p=>{
  const on=levelsOf(p);
  return panel(
    pickRow('Name',`<input id="polName" value="${esc(drafted('polName',p.name))}">`),
    pickRow('Description',`<input id="polDesc" value="${esc(drafted('polDesc',p.desc))}">`),
    ...POLICY_LEVELS.device.map(([key,field,words])=>levelPick(p.id,on[key],field,words,JUMP_LEVELS)));
};

// One audience's settings, each one three-way control. Screen Control offers
// nothing above Screen View.
function levelsTab(p,side,label){
  const on=levelsOf(p);
  const view=on[side==='agent'?'agentView':'view'];
  return namedPanel(label,...POLICY_LEVELS[side].map(([key,field,words])=>levelPick(p.id,on[key],field,words,
    key==='elevate'||key==='agentElevate'?ELEVATE_LEVELS:LEVELS,
    key==='control'||key==='agentControl'?view:'allow')));
}
const controlTab=p=>levelsTab(p,'person','People');
const agentTab=p=>levelsTab(p,'agent','Agents');

// Each setting as the draft has it, else as the record does, under the
// record's own keys; the draft holds them under the names the app server takes.
function levelsOf(p){
  const d=DRAFT_FOR===p.id?DRAFT:{};
  const out={};
  for(const [key,field] of ALL_LEVELS)out[key]=d[field]===undefined?p[key]:d[field];
  return out;
}

const policyBody=()=>({name:boxVal('polName')||undefined,
  description:boxVal('polDesc'),
});

const policyDraftBody=id=>DRAFT_FOR===id?{...DRAFT}:{};

async function savePolicy(id){
  harvest();
  const body={...policyBody(),...policyDraftBody(id)};
  await mutate(`/policies/${id}`,{method:'PATCH',body});
}
async function createPolicy(){
  // A setting left as it is takes the app server's default, which is the one shown.
  harvest();
  const body={...policyDraftBody(NEW_ID('policy')),...defined(policyBody())};
  await mutate(`/policies`,{method:'POST',body:{...body,name:body.name||'Untitled'}});
}
async function deletePolicy(id){
  await mutate(`/policies/${id}`,{method:'DELETE'});
}
