/* The console: its state, the app server loaders, the shell, routing and render. Each section of the app is a page of its own, html/<page>.html, which loads this file and its own script. */

let ME_USER=null;
let users={}, devices=[], NOW_DEVICES=[], MEMBER_ROWS=[], sessions=[], POLICIES=[], SEGMENTS=[],
    audit=[], auditTotal=0, SEGMENT_MEMBERSHIPS=[],
    GROUPS=[], PERSONAL=[], CODES=[];



// An audit row as the app server answers it, read with resolve=true. actor_email and
// actor_name are the row's own columns, copied when it happened, so they read
// the same after somebody is removed or renamed; a name alone is not an
// identity, so the two are shown together. A guest has no address, and is the
// name they were invited under, said to be a guest. The Device is its name as
// it was then, copied onto the row.
const asAudit=x=>({id:x.id,ts:x.ts,
  user:x.actor_type==='guest'?`${x.actor_name||'Somebody'} (guest)`
    :x.actor_name&&x.actor_email?x.actor_name+' <'+x.actor_email+'>':x.actor_email||x.actor_name||'',
  device:x.device_name||x.device_id||'',
  ip:x.ip||'',
  who:x.actor_type||'',method:x.method||'',path:x.path||'',code:x.status||0,body:x.payload||''});


let LOADED=new Set();
const LOADING=new Set();
let MY_SESSIONS=[];

let DRAFT={},DRAFT_FOR='';

function draftFor(id){
  if(DRAFT_FOR!==id){DRAFT={};DRAFT_FOR=id}
  return DRAFT;
}

function dropDraft(){DRAFT={};DRAFT_FOR='';FORM_REC=null}
const memberSet=(rows,key,userId)=>rows.filter(x=>x.user_id===userId).map(x=>x[key]).sort().join(',');

// Only the tab on screen is in the document.
let FORM_REC=null;
const FORM_FIELDS={
  polName:['name',p=>p.name],
  polDesc:['description',p=>p.desc],
  segName:['name',g=>g.name],
  segDesc:['description',g=>g.desc],
  grpName:['name',g=>g.name],
  grpDesc:['description',g=>g.desc],
  // A Device's.
  ndName:['name',n=>n.name],
  ndPolicy:['policy_id',n=>n.policy],
  ndSegment:['segment_id',n=>n.segment],
  ndGroup:['group_id',n=>n.group],
  ndPersonInstruction:['person_instruction',n=>deviceSaid(n.id).person_instruction||''],
  ndNotes:['person_notes',n=>n.notes],
  ndAgentInstruction:['agent_instruction',n=>deviceSaid(n.id).agent_instruction||''],
  ndAgentNotes:['agent_notes',n=>n.agentNotes],
  // A member's. Segments and Policies are sets, drafted as the ids ticked,
  // sorted and joined, so a set ticked back to what it was is no change.
  memRole:['role',m=>m.role],
  // Only a member being added has these as fields: the rest show them.
  memEmail:['email',m=>m.email],
  memFirstName:['first_name',m=>m.firstName],
  memLastName:['last_name',m=>m.lastName],
  memPassword:['password',m=>m.password],
  // The time frame as the fields show it, in this browser's own zone; Save
  // turns it into the app server's UTC.
  memFrom:['active_from',m=>localTime(m.from)],
  memUntil:['active_until',m=>localTime(m.until)],
  memSegments:['segments',m=>memberSet(SEGMENT_MEMBERSHIPS,'segment_id',m.id)],
  // A member's assigned Devices, as the ones assigned when the tab read them.
  memDevices:['devices',m=>listedOf(m.id)],
  // Whether every Segment made from now on is given too.
  memNewSegments:['new_segments',m=>m.newSegments],
};
function harvest(){
  if(!FORM_REC||!DRAFT_FOR)return;
  for(const id in FORM_FIELDS){
    const el=document.getElementById(id);
    if(!el)continue;
    const [key,had]=FORM_FIELDS[id];
    let before;
    try{before=had(FORM_REC)}catch(e){continue}
    // A switch says what it is by being ticked; its .value is the word "on"
    // whether it is ticked or not.
    const tick=el.type==='checkbox';
    const now=tick?el.checked:el.value;
    const was=tick?!!before:(before==null?'':before);
    if(now===was)delete DRAFT[key];
    else DRAFT[key]=now;
  }
}
// What a field should show: whatever the draft holds for it, else the record.
const drafted=(id,fallback)=>{
  const f=FORM_FIELDS[id];
  return f&&DRAFT[f[0]]!==undefined?DRAFT[f[0]]:fallback;
};
// For a control that is not an input, so harvest cannot read it off the page.
function draft(id,value){
  const f=FORM_FIELDS[id];
  if(!f)return;
  let before;
  try{before=f[1](FORM_REC)}catch(e){before=undefined}
  if(value===before)delete DRAFT[f[0]]; else DRAFT[f[0]]=value;
}

// The record a New dialog is filling in.
const NEW_ID=kind=>'new:'+kind;
// Opening a form is what claims the draft, and claiming it empties whatever the
// last one left behind.
function forming(rec){
  // A link to a record that has gone opens nothing rather than throwing.
  if(!rec)return rec;
  draftFor(rec.id);
  FORM_REC=rec;
  return rec;
}

const DEVICE_AUDIT={};

// What a Connection is, in words: a person's browser, an agent signed in
// through its app, an API key, or a guest.
const kindOf=s=>({guest:'Guest',agent:'Agent',api_key:'API Key'})[s.kind]||'Person';

// A dialog's Audit tab, a page at a time: each page is read from the app server as
// it is turned to, and the app server says how many there are. What was on screen
// stays there until the next page arrives.
const DIALOG_ROWS=10;
function trailOf(cache,key,narrow){
  const page=DIALOG_PAGE;
  lazy(cache,key,async()=>{
    const r=await api(`/audit?`+qs({...narrow,page:page-1,limit:DIALOG_ROWS,resolve:true}));
    return {rows:r.audit.map(asAudit),total:r.total};
  },page);
}
const trailPages=t=>Math.max(1,Math.ceil((t.total||0)/DIALOG_ROWS));
const deviceAudit=id=>trailOf(DEVICE_AUDIT,id,{device_id:id});

let DEVICES_SEGMENT=null;
// grantsOf is the pairs of member and record the rows' lists of ids give,
// each with its record beside it as ?resolve=true answered it, under one.
const grantsOf=(rows,ids,key,records,one)=>rows.flatMap(m=>(m[ids]||[]).map(id=>({user_id:m.user_id,[key]:id,
  ...(records?{[one]:(m[records]||[]).find(x=>x.id===id)||null}:{})})));
const TOTALS={devices:0,personal:0,sessions:0,members:0,mine:0,groups:0,policies:0};
// The page and rows-per-page the current view is on.
const pageOf=view=>VIEW===view?{page:PAGE-1,limit:PER}:{page:0,limit:PER};
function narrowing(view){
  const st=narrowed(view);
  return {q:st.q.trim(),
    sort:st.sort.key||'',
    dir:st.sort.key?(st.sort.dir===1?'asc':'desc'):'',
    ...pageOf(view)};
}

// A Connection is live while nothing revoked it and it has not run out; the
// Closed tab is the ones somebody revoked (one that ran out is swept away).
const liveOrClosed=view=>narrowed(view).seg===1?{revoked_at_from:1}:{revoked_at:null,expires_at_from:NOW()};

// The Devices lists are narrowed to a Segment, so they wait for the Segments.
const segmentsFirst=()=>LOADED.has('segments')?null:pullOnce('segments');

const LOADERS={
  // Every instruction this person may read, for the Instructions page. Anywhere
  // else what applies is read on the Connect page, for its Device.
  instructions:{read:()=>api('/instructions'),apply:r=>{INSTRUCTIONS=r.instructions}},
  devices:{read:async()=>{
    await segmentsFirst();
    const st=narrowed('devices');
    // Which Segment this page of Devices is for, remembered here and in this
    // browser, which opens on it next time.
    DEVICES_SEGMENT=devicesSegment();
    if(DEVICES_SEGMENT)store.set(SEGMENT_KEY,DEVICES_SEGMENT);
    // What is shared with the caller, and the sessions, are in the yellow
    // table, not here.
    return api(`/devices?`+qs({...narrowing('devices'),
      segment_id:DEVICES_SEGMENT,session:false,shared_by:null,resolve:true}))},
    apply:r=>{devices=r.devices.map(asDevice);TOTALS.devices=r.total;
      devices.forEach(n=>{DEVICE_ONE[n.id]=n})}},
  // Every personal Device this person reaches, in any Segment.
  personal:{url:()=>`/devices?`+qs({...narrowing('personal'),
      segment_id:null,session:false,resolve:true}),
    fallback:{devices:[],total:0},
    apply:r=>{PERSONAL=r.devices.map(asDevice);TOTALS.personal=r.total;
      PERSONAL.forEach(n=>{DEVICE_ONE[n.id]=n})}},
  // The permanent join codes, each with its Segment and Policy.
  codes:{read:()=>readAll('/join-codes','codes',{kind:'permanent',resolve:true}),
    fallback:{codes:[]},
    apply:r=>{CODES=r.codes||[]}},
  // The yellow table's own read: what the caller reaches for now rather than
  // for good. The Devices shared with them while their host is on, whatever
  // Segment the page is on, or the temporary sessions in the Segment it is on
  // -- neither of which the list under it holds. One read, the two as any=
  // alternatives.
  now:{read:async()=>{
      await segmentsFirst();
      const any=f=>'&any='+encodeURIComponent(f);
      return api(`/devices?`+qs({sort:'name',resolve:true,limit:200})
        +any('shared_by_from=')+any(`session=true,segment_id=${devicesSegment()||''},shared_by=`));
    },
    fallback:{devices:[]},
    apply:r=>{
      const seen=new Set();
      NOW_DEVICES=r.devices.map(asDevice).filter(n=>(n.sharedBy||n.session)&&!seen.has(n.id)&&seen.add(n.id));
      NOW_DEVICES.forEach(n=>{DEVICE_ONE[n.id]=n})}},
  // Away from their own page Policies are a picker and a lookup for a name,
  // so they are asked for whole there, as Segments and Groups are.
  policies:{read:()=>VIEW==='policy'?api(`/policies?`+qs(narrowing('policy'))):readAll(`/policies`,'policies'),
    fallback:{policies:[],total:0},
    apply:r=>{TOTALS.policies=r.total||0;POLICIES=r.policies.map(asPolicy)}},
  segments:{read:()=>VIEW==='segments'
      ? api(`/segments?`+qs(narrowing('segments')))
      // Away from its own page the Segments list is a picker and a lookup for a
      // name, and a page of ten would hide the eleventh from both -- the same
      // reason the Groups list is asked for whole there.
      : readAll(`/segments`,'segments'),
    fallback:{segments:[],total:0},
    apply:r=>{TOTALS.segments=r.total||0;
      SEGMENTS=r.segments.map(asNamed)}},
  sessions:{url:()=>`/sessions?`+qs({...narrowing('sessions'),...liveOrClosed('sessions'),resolve:true}),
    apply:r=>{
    TOTALS.sessions=r.total||0;
    // Who each one is comes with it: the row says user_id, and resolve=true
    // puts that member beside it.
    // A guest's has no member behind it.
    sessions=r.sessions.map(s=>({id:s.id,user:s.user_id,kind:s.kind,name:s.name||'',client:s.client_id||'',
      who:s.user?{...s.user,name:personName(s.user)||s.user.email}:{name:s.kind==='guest'?'Guest':s.user_id,email:'',role:''},
      ip:s.ip||'—',agent:s.user_agent||'',via:s.via||'',created:s.created_at,used:s.last_used_at||s.created_at,
      expires:s.expires_at,revoked:s.revoked_at}));
  }},
  members:{url:()=>`/members?`+qs({...narrowing('members'),
      ...(narrowed('members').seg===1?{disabled_at_from:1}:{disabled_at:null}),resolve:true}),
    apply:r=>{
    TOTALS.members=r.total||0;
    // from and until are the access time frame, unix seconds, 0 for none.
    const rows=r.members.map(m=>({id:m.user_id,role:m.role,
      email:m.email,firstName:m.first_name||'',lastName:m.last_name||'',name:personName(m)||m.email,
      lastLogin:m.last_login_at,disabled:m.disabled_at||0,
      from:m.active_from||0,until:m.active_until||0,
      newSegments:!!m.new_segments}));
    rows.forEach(m=>{users[m.id]={name:m.name,email:m.email,role:m.role}});
    MEMBER_ROWS=rows;
    // Which Segments each member on the page was given, from the ids on
    // their row, with the Segment beside it where it was resolved.
    SEGMENT_MEMBERSHIPS=grantsOf(r.members,'segment_ids','segment_id','segments','segment')}},
  // The settings, read by the Settings tabs alone.
  settings:{read:()=>api('/settings'),apply:r=>{SETTINGS=asSettings(r)}},
  groups:{read:()=>VIEW==='groups'
      ? api(`/groups?`+qs(narrowing('groups')))
      // Away from its own page the Groups list is a picker on a Device and an
      // instruction to put in front of somebody, and a page of ten hid both
      // from the eleventh Group onwards.
      : readAll(`/groups`,'groups'),
    fallback:{groups:[],total:0},
    apply:r=>{TOTALS.groups=r.total||0;
      GROUPS=r.groups.map(asNamed)}},
  audit:{url:()=>`/audit?`+qs({...narrowing('audit'),resolve:true}),
  apply:r=>{
    auditTotal=r.total;
    audit=r.audit.map(asAudit)}},
  mine:{read:()=>readAll('/sessions','sessions',{user_id:'me',sort:'last_used_at',dir:'desc'}),
    fallback:{sessions:[],total:0},apply:r=>{
    // The same shape the Connections list holds, so liveSession and the badges
    // read one kind of session and not two.
    TOTALS.mine=r.total||0;
    MY_SESSIONS=r.sessions.map(s=>({id:s.id,
      kind:s.kind,name:s.name||'',client:s.client_id||'',ip:s.ip||'—',agent:s.user_agent||'',via:s.via||'',used:s.last_used_at||s.created_at,
      expires:s.expires_at,revoked:s.revoked_at}));
  }},
};

// A list holds one page now, so the Device a Connect screen or a dialog is
// open on is often not in it.
const DEVICE_ONE={};
let DEVICE_ASKED='';
async function deviceOne(id){
  if(!id||DEVICE_ASKED===id)return;
  DEVICE_ASKED=id;
  try{
    const r=await api(`/devices?`+qs({id,resolve:true}));
    DEVICE_ONE[id]=r.devices[0]?asDevice(r.devices[0]):null;
  }catch(e){DEVICE_ONE[id]=null}
  render();
}

// The Devices under one Segment, and under one Policy: asked for when that tab
// is opened and not before, and narrowed by the app server rather than sifted out of
// a list of every Device.
const SOME_DEVICES={};
const someDevices=(key,query)=>lazy(SOME_DEVICES,key,async()=>{
  const r=await readAll(`/devices`,'devices',{...query,resolve:true});
  return {rows:r.devices.map(asDevice),total:r.total};
});
const someTable=(key,draw)=>lazyView(SOME_DEVICES[key],got=>draw(got.rows),{
  failed:e=>`<div class="empty"><b>Could Not Read the Devices</b>${esc(e)}</div>`});

// The ways in, as the Sign-in tab and a Connection name them.
const WAYS_IN=[['password','Password'],['sso','Single Sign-On'],['iap','Identity-Aware Proxy']];
// A guest's Connection came in by its link, which no sign-in offers.
const wayName=v=>v==='link'?'Guest Link':(WAYS_IN.find(w=>w[0]===v)||['',v||'—'])[1];

// Only what the screen draws.
const NEEDS={
  // groups too: a row names its Group out of the Group list, not off the row.
  devices:['devices','now','segments'],
  personal:['personal'],
  codes:['codes','segments','policies'],
  devicesettings:['settings'],
  signin:['settings'],
  auditsettings:['settings'],
  groups:['groups'],
  sessions:['sessions'],
  members:['members'],
  policy:['policies'],
  segments:['segments'],
  audit:['audit'],
  agents:[],
  instructions:['instructions'],
};
// What a page reads for this person: a Limited member's pages read only what
// is theirs to read, the rest being refused them.
const needsOf=view=>(NEEDS[view]||[]).filter(k=>!can.limited()||LIMITED_READS.has(k));

// Which loader a view's own controls -- its search, its tabs, its sort, its
// page -- are parameters of.
const SERVED={devices:'devices',personal:'personal',sessions:'sessions',
  members:'members',audit:'audit',policy:'policies',segments:'segments',
  groups:'groups'};
function served(view){const k=SERVED[view];if(k)invalidate(k)}
// Every list's search box is a query parameter, as every list is read.
const SEARCHED=new Set(Object.keys(SERVED));

// Each list's read in flight, with the ask it answers.
const INFLIGHT=new Map();
// How many times each list was let go of: a read started before the last is
// for what was asked then, such as Disabled before Active was pressed.
const GEN={};

async function pull(k){
  const L=LOADERS[k];
  try{return await(L.read?L.read():api(L.url()))}
  catch(e){if(!('fallback'in L))throw e; return L.fallback}
}

// One read of list k at a time for the same ask. A read for an older one is
// not waited on: its answer is dropped, and k is read again as asked now.
function pullOnce(k){
  const gen=GEN[k]||0,going=INFLIGHT.get(k);
  if(going&&going.gen===gen)return going.done;
  const done=pull(k)
    .then(r=>{if((GEN[k]||0)===gen)LOADERS[k].apply(r)})
    .catch(e=>{console.warn('load',k,e.message)})
    .then(()=>{
      if(INFLIGHT.get(k)!==entry)return;
      INFLIGHT.delete(k);LOADING.delete(k);
      if((GEN[k]||0)===gen)LOADED.add(k);
      bar();
    });
  const entry={gen,done};
  INFLIGHT.set(k,entry); LOADING.add(k); bar();
  return done;
}

async function fetchKeys(keys){
  const missing=keys.filter(k=>LOADERS[k]&&!LOADED.has(k));
  if(missing.length)await Promise.all(missing.map(pullOnce));
}

function bar(){
  const el=document.getElementById('bar');
  if(el)el.classList.toggle('on',LOADING.size>0&&!QUIET);
}

// Counts every list let go of, so a read that started before one was asked
// for again knows it is older.
let ASKED=0;
function invalidate(...keys){ASKED++;keys.forEach(k=>{LOADED.delete(k);GEN[k]=(GEN[k]||0)+1})}

async function refreshAll(){
  LOADED=new Set(); INFLIGHT.clear();
  emptyCaches();
  DEVICE_ASKED='';
  await fetchKeys(needsOf(VIEW));
  render();
}

// The Devices pages read their lists again every 30 seconds while they are
// open, so a Device going offline or coming back shows without a reload. The
// rows on screen stay until the new ones arrive, with no bar,
// and only what changed is drawn again. Every round reads, whatever is in
// use; one with a dialog open keeps what it read for the dialog's closing,
// since a redraw under it would open it again.
let QUIET=false;
const REFRESHED=['devices'];
const LIVE_LISTS=['devices','now'];
setInterval(async()=>{
  if(QUIET||!ME_USER||!REFRESHED.includes(VIEW)||currentView()!==VIEW)return;
  const view=VIEW,asked=ASKED;
  // Only the Devices themselves change on their own; the Segments picker
  // does not, and is read when somebody changes it.
  const keys=needsOf(view).filter(k=>LIVE_LISTS.includes(k)&&LOADED.has(k)&&!INFLIGHT.has(k));
  QUIET=true;
  try{
    const read=await Promise.all(keys.map(k=>{const L=LOADERS[k];
      return Promise.resolve().then(()=>L.read?L.read():api(L.url())).catch(()=>null)}));
    // Anything asked for since is newer than this, and wins.
    if(ASKED!==asked||VIEW!==view)return;
    keys.forEach((k,i)=>{if(read[i])LOADERS[k].apply(read[i])});
  }finally{QUIET=false}
  if(currentView()===view&&!document.querySelector('#app>dialog'))render();
},30000);

// The five roles in order, the same order the app server ranks them in, and the
// name a person reads for each: the wire's word is the code's, not theirs.
const RANKS={limited:0,operator:1,power:2,admin:3,owner:4};
const ROLE_NAMES={limited:'Limited',operator:'Operator',power:'Power User',admin:'Admin',owner:'Owner'};
const roleName=r=>ROLE_NAMES[r]||r;
// The whole trail and everybody's Connections are an admin's; below
// that, a Device's own trail on its record and your own Connections on your
// profile.
const ADMIN_ONLY=['audit','auditsettings','sessions','signin','devicesettings'];
// A Limited member changes nothing in the console, so these are the only
// pages the menu gives them.
const LIMITED_PAGES=['devices','personal','agents','docs'];
// And the only lists those pages read for them: the rest would be refused.
const LIMITED_READS=new Set(['devices','now','mine','personal']);
// The role of the person signed in, as readMe answers it.
const ROLE=()=>ME_USER&&ME_USER.role||'';
// What the person signed in may do, by the rank of their role: at(role) is
// that role or one above it. Changing any
// record is an Operator's; instructions are a Power User's to write;
// Policies, Segments and members an Admin's.
const can={
  at:role=>(RANKS[ROLE()]||0)>=RANKS[role],
  limited:()=>ROLE()==='limited',
  edit:()=>can.at('operator'),
  instruct:()=>can.at('power'),
  power:()=>can.at('power'),
  admin:()=>can.at('admin'),
  owner:()=>can.at('owner'),
};

// The menu, in its order, with a rule between its groups.
const MENU=['devices','groups','',
  'segments','policy','instructions','members','audit','','agents','docs'];

// Shown, never hidden: what a Device tells the next person is worth reading
// whether or not you are the one who may change it. A Power User writes a
// Device's and a Group's; where more is needed, the caller says so.
const instruction=(label,id,text,rows,may=can.instruct())=>blockRow(label,
  may
    ?`<textarea id="${id}" rows="${rows}">${esc(text||'')}</textarea>`
    :`<textarea rows="${rows}" disabled>${esc(text||'')}</textarea>`);

const P=id=>POLICIES.find(p=>p.id===id);
// The Policies this account may name on a join code: every one it is shown,
// which is every one from an Operator up.
const nameablePolicies=()=>POLICIES;
// The Policies this account may set on a Device: none below power, and for a
// power user and up any.
const assignablePolicies=()=>can.at('power')?nameablePolicies():[];

// A Segment says who reaches a Device; the Policy says what may be done to it.
const G=id=>SEGMENTS.find(g=>g.id===id);
// No Segment and no Policy outranks another.

// A Group is a label and nothing more: it decides nothing about who reaches a
// Device, which is its Segment, or what may be done to it, which is its
// Policy.
const R=id=>GROUPS.find(g=>g.id===id);
const ME=()=>ME_USER?ME_USER.id:'';
// Which Session this browser is on. readMe answers it once; the Connections
// lists compare against it rather than carrying a flag on every row.
const MY_SESSION=()=>ME_USER?ME_USER.session_id||'':'';
const friendly=t=>t?new Date(t*1000).toLocaleString(undefined,
  {dateStyle:'medium',timeStyle:'short'}):'—';
// The list holds one page; a Device opened on its own is kept beside it.
const N=id=>devices.find(n=>n.id===id)||DEVICE_ONE[id]||undefined;
const U=id=>users[id]||{name:'System',email:''};
const initials=name=>(name||'').split(' ').filter(Boolean)
  .map(x=>x[0]).join('').slice(0,2).toUpperCase();
// A Device's status, Online while any connection is (asDevice).
const statusB=n=>b(n.status==='online'?'Online':'Offline',n.status==='online'?'ok':'');
// A Device's connections as chips on one line: the first two, then a count
// of the rest with their names in its tooltip, so a row stays one line high.
const connChips=n=>{
  const all=n.connections,rest=all.slice(2);
  return `<div class="conns">${all.slice(0,2).map(c=>connChip(n,c)).join('')}${rest.length
    ?`<span class="m" title="${esc(rest.map(c=>c.name).join(', '))}">+${rest.length}</span>`:''}</div>`;
};

// A picker whose choices have not arrived: the same control, empty and still.
const readingPick=label=>`<select aria-label="${esc(label)}" disabled><option></option></select>`;
// A page: its tools, and what is under them. No title: the menu and the top
// bar already say which page it is. A page still being read is its tools with
// nothing under them yet; the bar at the top is all that says it is being read.
// A page with places of its own (side) has them in the menu, beside the
// console's: shown and put away with it, a drawer with it on a phone.
let READING=false;
const page=(tools,body,side)=>{
  if(READING)body='';
  return `<div class="tools" id="pageTools">${tools||''}</div><div id="pageBody">${body}</div>${
    side===undefined?'':`<div class="subnav" id="pageSide">${side}</div>`}`;
};
let PAGE=1;
let PER=Number(store.get('vs.per'))||10;
const PER_CHOICES=[10,25,50,100];


function setPer(n){
  PER=Number(n)||10;
  store.set('vs.per',PER);
  PAGE=1;
  served(VIEW);
  syncRoute();
  render();
}

const pager=total=>{
  if(!total)return'';
  const pages=Math.max(1,Math.ceil(total/PER));
  const from=(PAGE-1)*PER+1,to=Math.min(PAGE*PER,total);
  return `<div class="pager"><span>${from}–${to} of ${total}</span>
    <select aria-label="Rows per page"
      onchange="setPer(this.value)">${pickOptions(PER_CHOICES,PER,{value:n=>n,label:n=>n})}</select>
    <span class="right"><span>Page ${PAGE} of ${pages}</span>
      <button class="btn icon" type="button" aria-label="Previous page" ${PAGE<=1?'disabled':''} onclick="goPage(${PAGE-1})">${I.prev}</button>
      <button class="btn icon" type="button" aria-label="Next page" ${PAGE>=pages?'disabled':''} onclick="goPage(${PAGE+1})">${I.next}</button></span></div>`;
};
const LIST={};
const narrowed=v=>LIST[v]||(LIST[v]={q:'',seg:0,segment:'',sort:{key:null,dir:1}});

function sortChanged(view,key){
  const st=narrowed(view).sort;
  if(st.key!==key){st.key=key;st.dir=1}
  else if(st.dir===1){st.dir=-1}
  else{st.key=null;st.dir=1}
  PAGE=1;
  served(view);
  syncRoute();
  render();
}

const sortTh=(view,key,label)=>{
  const st=narrowed(view).sort;
  return{label,onclick:call('sortChanged',view,key),on:st.key===key,asc:st.key===key&&st.dir===1};
};

const SEGS={
  sessions:['Active','Closed'],
  members:['Active','Disabled'],
};

const liveSession=s=>!s.revoked&&s.expires>NOW();
// The Connection this browser is holding.
const youAre=s=>s.id===MY_SESSION()?b('Your Session','acc'):'';

let TYPING=null;

// Typing is a request per list now, so it waits for the typing to stop.
function searchChanged(view,value){
  narrowed(view).q=value;
  PAGE=1;
  if(SEARCHED.has(view)){
    clearTimeout(TYPING);
    TYPING=setTimeout(()=>{served(view);syncRoute();render()},250);
    render();
    return;
  }
  syncRoute();
  render();
}

function segChanged(view,i){
  narrowed(view).seg=i;
  PAGE=1;
  served(view);
  syncRoute();
  render();
}

// Every page of the console, by the view it draws, and what the address calls
// it: /<page>, and /<page>/<record> with a record open. Each is a document of
// its own, html/<page>.html. A tab of a page is a view of its own at
// /<page>/<tab>, in the same document.
const SECTIONS={devices:'devices',personal:'devices/personal',codes:'devices/join-codes',devicesettings:'devices/settings',
  groups:'groups',segments:'segments',policy:'policy',instructions:'instructions',
  members:'team',sessions:'team/connections',signin:'team/settings',
  audit:'audit',auditsettings:'audit/settings',
  agents:'agents',docs:'docs',profile:'profile'};
const VIEWS=Object.fromEntries(Object.entries(SECTIONS).map(([view,name])=>[name,view]));
// Sections that open as a dialog over the page. Their own addresses are the
// Devices page with the dialog open over it.
const DIALOG_SECTIONS=new Set(['profile']);
// The document a view is drawn in: the console's one, for every view.
const docOf=view=>SECTIONS[view]?'console':'';

// The tabs of a page, in their order, each a view. The first is the page's
// own view, the one the menu names.
const PAGE_TABS={
  devices:[['devices','Devices'],['personal','Personal'],['codes','Permanent Codes'],['devicesettings','Settings']],
  members:[['members','Team'],['sessions','Connections'],['signin','Settings']],
  audit:[['audit','Audit'],['auditsettings','Settings']],
};
// The page a view is a tab of: the view itself when it is no tab.
const pageOfView=view=>(Object.entries(PAGE_TABS).find(([,tabs])=>tabs.some(([v])=>v===view))||[view])[0];
// Who sees a tab, past who sees its page. Personal is there while Personal
// Devices are enabled.
const TAB_ROLE={codes:'power',devicesettings:'admin',sessions:'admin',signin:'admin',auditsettings:'admin'};
const tabSeen=view=>(view!=='personal'||(ME_USER&&ME_USER.personal_devices))&&(!TAB_ROLE[view]||can.at(TAB_ROLE[view]));
// The tabs this person sees on the page view is on. Every page has them: a
// page that is one view has one tab, named for the page.
const tabsOf=page=>PAGE_TABS[page]||[[page,VIEW_NAMES[page]||'ViewScale']];
const tabsShown=view=>tabsOf(pageOfView(view)).filter(([v])=>tabSeen(v));

// A route is an address as the console says it: the view, the record open in
// it, and what the list is narrowed to, such as members/usr_1?q=a. An address
// that is no page of the console has none. A tab's two-part address is tried
// first.
const routeOf=({pathname,search})=>{
  const parts=pathname.slice(1).split('/');
  const tab=parts.slice(0,2).join('/');
  if(parts.length>1&&VIEWS[tab])return [VIEWS[tab],...parts.slice(2)].join('/')+search;
  return VIEWS[parts[0]]?[VIEWS[parts[0]],...parts.slice(1)].join('/')+search:'';
};
const routePath=()=>routeOf(location)||'devices'+location.search;
const addressOf=route=>{
  const view=route.split(/[/?]/)[0];
  return '/'+SECTIONS[view]+route.slice(view.length);
};
const hereNow=()=>location.pathname+location.search;

// Going somewhere: every page of the console is this document at another
// address.
function goTo(route){
  // A record of the list on screen, or Add, opens over the list, which keeps
  // what it was narrowed to: its search, tab, sort and page are in the address.
  const view=route.split(/[/?]/)[0];
  if(route!==view&&!route.includes('?')&&(view===VIEW||DIALOG_SECTIONS.has(view)))route+=location.search;
  if(docOf(view)!==docOf(VIEW)){location.assign(addressOf(route));return}
  const to=addressOf(route);
  if(to===hereNow())return;
  history.pushState(null,'',to);
  routeChanged();
}
// Somewhere this person may not be, such as a page above their role: the
// address is replaced, once the drawing under way is done.
function redirectTo(route){
  history.replaceState(null,'',addressOf(route));
  setTimeout(routeChanged);
}
// A link to a page of the console goes there the same way.
document.addEventListener('click',e=>{
  const a=e.target.closest&&e.target.closest('a[href]');
  if(!a||e.defaultPrevented||e.button||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey)return;
  const route=a.origin===location.origin?routeOf(a):'';
  if(route&&docOf(route.split(/[/?]/)[0])===docOf(VIEW)){e.preventDefault();goTo(route)}
});

let OURS='';
function syncRoute(){
  const view=VIEW,state=narrowed(view),parts=[];
  if(state.q.trim())parts.push('q='+encodeURIComponent(state.q.trim()));
  if(state.seg)parts.push('seg='+state.seg);
  if(state.segment)parts.push('segment='+encodeURIComponent(state.segment));
  if(state.sort.key)parts.push('sort='+encodeURIComponent(state.sort.key),'dir='+(state.sort.dir===1?'asc':'desc'));
  if(PAGE>1)parts.push('page='+PAGE);
  OURS=location.pathname+(parts.length?'?'+parts.join('&'):'');
  // The entry keeps its state: that is where the scroll position is held.
  history.replaceState(history.state,'',OURS);
}

function readRoute(){
  const [path,query]=routePath().split('?');
  const view=path.split('/')[0];
  const state=narrowed(view);
  const params=new URLSearchParams(query||'');
  state.q=params.get('q')||'';
  state.seg=Number(params.get('seg')||0)||0;
  state.segment=params.get('segment')||'';
  state.sort={key:params.get('sort')||null,dir:params.get('dir')==='desc'?-1:1};
  // The page belongs to the view the address names.
  ROUTE_PAGE={view,page:Math.max(1,Number(params.get('page'))||1)};
}
let ROUTE_PAGE={view:'',page:1};

// Where this history entry was scrolled to -- the page, and the list, which
// scrolls inside itself -- kept on the entry so that coming back to it, from
// the Connect page or with Back, lands there again.
const listBox=()=>document.querySelector('#pageBody .tw:not(.now)');
const scrolledTo=()=>{const s=history.state||{};return s.y||s.t||s.l?{y:s.y||0,t:s.t||0,l:s.l||0}:null};
let SCROLL_BACK=scrolledTo();
let SCROLL_SAVING=null;
document.addEventListener('scroll',()=>{
  clearTimeout(SCROLL_SAVING);
  SCROLL_SAVING=setTimeout(()=>{
    const box=listBox();
    try{history.replaceState({...(history.state||{}),y:window.scrollY,
      t:box?box.scrollTop:0,l:box?box.scrollLeft:0},'',location.href)}catch(e){}
  },150);
},{passive:true,capture:true});

const search=view=>`<input id="search-${view}" placeholder="Search…" aria-label="Search"
  value="${esc(narrowed(view).q)}" oninput="searchChanged(${literal(view)},this.value)">`;

// Buttons, so a keyboard reaches them and a screen reader says which is on.
const seg=view=>`<div class="seg" role="group">${(SEGS[view]||[]).map((label,i)=>
  `<button type="button" class="${narrowed(view).seg===i?'on':''}" aria-pressed="${narrowed(view).seg===i}"
     onclick="${call('segChanged',view,i)}">${label}</button>`).join('')}</div>`;

// A Devices list is the list for one Segment and never for all of them: the
// one last shown in this browser, else the first.
const SEGMENT_KEY='vs.devices.segment';
function openingSegment(){
  const segs=SEGMENTS;
  if(!segs.length)return '';
  const held=store.get(SEGMENT_KEY);
  return segs.some(g=>g.id===held)?held:segs[0].id;
}
const devicesSegment=()=>{
  const chosen=narrowed('devices').segment;
  return chosen&&SEGMENTS.some(g=>g.id===chosen)?chosen:openingSegment();
};

const nothingFound=(view,next)=>stateLine('empty',next);
const go=v=>call('goTo',v);
// Closing a record goes back to the list as it was narrowed; opening one keeps
// that as goTo does.
const keepingNarrowing=route=>route+location.search;
const open=id=>`goTo(VIEW+'/'+${literal(String(id))})`;

// A list page: no title, since the menu says which page it is and the pager
// says how many; its search and tabs and whatever else narrows it, Add for
// whoever may add, and the table
// with its pager -- or, with no rows, the empty line. A list whose table
// stays when it has no rows says what its one row reads as empty.
// above is what stands over the table, whatever it holds: the Devices pages'
// yellow table.
function listPage({view,total,tools='',add,cols,rows,empty,above=''}){
  return page(search(view)+(SEGS[view]?seg(view):'')+tools
      +(add?`<span class="right">${btn('Add','p',go(add.to),'',add.label)}</span>`:''),
    above+(rows.length||empty!==undefined?table(cols,rows.join('')||empty)+pager(total):nothingFound(view)));
}

const show=(label,val)=>`<div class="field"><label>${label}</label><div>${val}</div></div>`;
// pickRow, blockRow and panel, every dialog's rows, are in common.js: the
// Connect page's Invite dialog is built of them too.
// Same panel with a word over it, for a tab holding more than one of them.
// A person's settings and an agent's are independent: a Policy can allow a
// person at the console what it asks first of an agent, or the other way round.




// The tab in front can sit outside a strip too narrow to hold them all, which
// leaves a dialog looking like it opened on whichever tab happens to be at the
// left.
function showChosenTab(app){
  const strip=app.querySelector('.tabs');
  if(!strip)return;
  const on=strip.querySelector('.tab.on');
  if(!on)return;
  const left=on.offsetLeft,right=left+on.offsetWidth;
  if(left<strip.scrollLeft)strip.scrollLeft=left;
  else if(right>strip.scrollLeft+strip.clientWidth)strip.scrollLeft=right-strip.clientWidth;
}

function modal(spec){
  // Most dialogs are a record opened from a list, and close by going back to
  // the list's address.
  const shut=spec.close||'close_()';
  // Read-only: every field in it disabled, nothing to save and nothing to
  // delete, for somebody whose role lets them look and not change. kept is
  // what they may still do.
  if(spec.readOnly)spec={...spec,save:null,danger:spec.kept||'',body:`<fieldset class="ro" disabled>${spec.body}</fieldset>`};
  // The x closes a dialog; a footer is for what else can be done in it.
  const foot=spec.save===null&&!spec.danger?'':`<div class="mfoot">${spec.danger||''}<div class="right">${spec.save===null?''
    :btn('Cancel','',shut)+`<button class="btn p" type="submit"${spec.saveOff?' disabled':''}>${spec.save||'Save'}</button>`}</div></div>`;
  return `<dialog class="${spec.size||''}" oncancel="event.preventDefault();${shut}"><form onsubmit="event.preventDefault();hold(this.querySelector('[type=submit]')||this,()=>{return ${spec.onsave||shut}})">
    <div class="mhead"><h2>${spec.title}</h2>${closeX(shut)}</div>
    ${spec.tabs?`<div class="tabs">${spec.tabs.map((t,i)=>`<button class="tab ${i===TAB?'on':''}" type="button" onclick="setTab(${i})">${t}</button>`).join('')}</div>`:''}
    <div class="mbody">${spec.body}</div>
    ${foot}
  </form></dialog>`;
}

let VIEW='devices',TAB=0;
// A dialog's Audit tab pages on its own, capped at ten and with no way to
// change that -- it is a look back, not a report, and a report is what the
// Audit page is for.
let DIALOG_PAGE=1;
function dialogPage(n){DIALOG_PAGE=Math.max(1,n);render()}
function dialogPaged(rows){
  const cap=10,pages=Math.max(1,Math.ceil(rows.length/cap));
  DIALOG_PAGE=Math.min(DIALOG_PAGE,pages);
  const from=(DIALOG_PAGE-1)*cap;
  return {slice:rows.slice(from,from+cap),pages};
}
const dialogPager=pages=>pages<=1?'':`<div class="pager"><span class="right">
    <span>Page ${DIALOG_PAGE} of ${pages}</span>
    <button class="btn icon" type="button" aria-label="Previous page" ${DIALOG_PAGE<=1?'disabled':''} onclick="dialogPage(${DIALOG_PAGE-1})">${I.prev}</button>
    <button class="btn icon" type="button" aria-label="Next page" ${DIALOG_PAGE>=pages?'disabled':''} onclick="dialogPage(${DIALOG_PAGE+1})">${I.next}</button>
  </span></div>`;
// Each page's name as the menu says it, and its tab's when it has one view.
const VIEW_NAMES={devices:'Devices',sessions:'Connections',
  groups:'Groups',segments:'Segments',policy:'Policy',instructions:'Instructions',members:'Team',audit:'Audit',
  agents:'Agents',docs:'Documentation'};
// The pages with places of their own in the menu (page's side).
const SIDED=new Set(['docs','instructions']);
function shell(view,content){
  const link=(v,l,n)=>`<a href="${addressOf(v)}" data-page="${v}"${SIDED.has(v)?' data-sided':''} class="${pageOfView(view)===v?'on':''}">${I[v]||''}${l}${n!==undefined?`<span class="n" id="count-${v}"${n?'':' hidden'}>${n}</span>`:''}</a>`;
  // Whether the menu has the admin's pages: the role once it is known, and
  // before that what it was last time, so the menu does not grow two entries
  // when the role arrives.
  const known=!BOOTING&&!!ROLE();
  const admin=known?can.admin():store.get('vs.admin')==='1';
  if(known)store.set('vs.admin',admin?'1':'0');
  const limited=known?can.limited():store.get('vs.limited')==='1';
  if(known)store.set('vs.limited',limited?'1':'0');
  const listed=v=>!(ADMIN_ONLY.includes(v)&&!admin)&&!(limited&&!LIMITED_PAGES.includes(v));
  // A page's tabs are in the top bar, after ViewScale, in place of its name.
  // Before the role is known they are the ones shown last time, or the first
  // alone, so the bar does not change under the page.
  const tabsKey='vs.tabs.'+pageOfView(view);
  let tabs;
  if(known){tabs=tabsShown(view);store.set(tabsKey,tabs.map(([v])=>v).join(','))}
  else{const had=(store.get(tabsKey)||'').split(',').filter(Boolean);
    const all=tabsOf(pageOfView(view));
    tabs=had.length?all.filter(([v])=>had.includes(v)):all.slice(0,1)}
  return `<div class="app">
  <div class="topbar tabbed">
    <button class="btn icon burger" type="button" aria-label="Hide the menu">${ico('menu','open')}${ico('x','close')}</button>
    <a class="brand" href="${addressOf('devices')}">${I.logo}<span class="bname">ViewScale</span></a>
    <div class="ptabs" role="tablist">${tabs.map(([v,label])=>
      `<a href="${addressOf(v)}" role="tab" aria-selected="${v===view}" class="${v===view?'on':''}">${label}</a>`).join('')}</div>
    <!-- One way to see what is new, on every page: the page loaded again. -->
    <button class="btn icon reload" type="button" aria-label="Refresh" title="Refresh"
      onclick="location.reload()">${I.refresh}</button>
    <!-- The account, from readMe rather than from the member list: the list
         arrives later, and until it did this read S, for the System that U()
         answers with when it has never heard of an id. -->
    <a class="av" href="#" aria-label="Profile" onclick="event.preventDefault();openProfile()"
      >${initials(ME_USER&&(personName(ME_USER)||ME_USER.email))}</a>
  </div>
  <div class="shell">
    <div class="drawer"></div>
    <aside>
      <!-- A group with nothing in it for this role goes, and its rule with it. -->
      <nav>${MENU.map(v=>!v?'<hr>':!listed(v)?''
        :link(v,VIEW_NAMES[v])).join('')
        .replace(/(<hr>)+/g,'<hr>').replace(/^<hr>|<hr>$/g,'')}</nav>
    </aside>
    <div class="main"><div class="page">${content}</div></div>
  </div></div>`;
}
// A settings tab: its fields, read from the settings, and Save, which sends
// what collect answers. A field typed into stays as it is while the page is
// drawn again, since nothing about it changes until Save.
function settingsPage(view,may,body,save){
  return page('',
    `<div class="form">${body}${may?saveFoot('saved-'+view,save):''}</div>`);
}
// Save under everything it sends, set apart by a rule as a dialog's footer is,
// rather than one more row of the form.
const saveFoot=(said,save)=>`<div class="formfoot"><span class="m" id="${said}"></span>${btn('Save','p',save)}</div>`;
// keys is each panel's key and its value: a panel saves its own key, one
// call each, in the order they are shown.
async function saveSettings(view,keys){
  try{
    for(const [key,value] of Object.entries(keys))
      await api(`/settings/${key}`,{method:'PATCH',body:{value}});
    invalidate('settings');await fetchKeys(['settings']);
    ME_USER=await readMe();
    render();
    const said=document.getElementById('saved-'+view);
    if(said)said.textContent='Saved.';
  }catch(e){fail(e)}
}
const numberField=(id,value,min,max,off)=>`<input id="${id}" type="number" min="${min}" max="${max}" class="narrow"
  value="${esc(value==null?'':String(value))}" ${off?'disabled':''}>`;

function close_(){
  dropDraft();
  closed();
}
function closed(){
  dropDraft();
  // What a dialog read when it opened -- its Devices tab, a Device's trail --
  // is read again when it opens next, rather than shown as
  // it was last time.
  emptyCaches();
  goTo(keepingNarrowing(VIEW));
}
function setTab(i){harvest();TAB=i;DIALOG_PAGE=1;render()}

const S={};

// The view this address draws: a dialog's own address is the Devices page
// under it.
const currentView=()=>{const v=routePath().split(/[/?]/)[0];return DIALOG_SECTIONS.has(v)?'devices':v};
// A dialog with an address of its own, closed: what is left is the Devices
// page, so that is the address.
function leftDialog(){
  if(DIALOG_SECTIONS.has(routePath().split(/[/?]/)[0]))history.replaceState(history.state,'',addressOf('devices'));
}


// Your own account is one record, not a list of them, so it opens the way a
// record opens everywhere else here: a dialog, from your initials, over
// whatever page is open.
let PROFILE_SHOWN=false;
// Its Connections tab shows the Active ones, or the Closed.
let MY_CLOSED=false;
function openProfile(){
  PROFILE_SHOWN=true;TAB=0;DIALOG_PAGE=1;MY_CLOSED=false;
  invalidate('mine');
  TOTP_SETUP=null;delete API_KEYS.all;
  fetchKeys(['mine']).then(render,fail);
}
function closeProfile(){
  dropDraft();
  PROFILE_SHOWN=false;leftDialog();render();
}

// What signed in, out of the user agent it sent.
function browserOf(agent){
  if(!agent)return '<span class="m">—</span>';
  const named=[['Edg/','Edge'],['OPR/','Opera'],['Firefox/','Firefox'],
    ['Chrome/','Chrome'],['Safari/','Safari']].find(([mark])=>agent.includes(mark));
  const on=[['Windows NT','Windows'],['Mac OS X','macOS'],['Android','Android'],
    ['iPhone','iPhone'],['Linux','Linux']].find(([mark])=>agent.includes(mark));
  if(!named&&!on)return `<span class="m" title="${esc(agent)}">${esc(agent.slice(0,24))}</span>`;
  return `<span title="${esc(agent)}">${esc([named&&named[1],on&&on[1]].filter(Boolean).join(' · '))}</span>`;
}


// An audit row is opened by handing the row itself over rather than by putting
// its id in the address: the same row is drawn on the Audit page, in a Connection,
// and on a Device's own Audit tab, and only the first of those is looking at
// the list the id could be found in again.
let AUDIT_SHOWN=null;
const AUDIT_ROWS={};
function openAudit(id){AUDIT_SHOWN=AUDIT_ROWS[id]||null;render()}
function closeAudit(){AUDIT_SHOWN=null;render()}

function auditRow(a,withDevice){
  AUDIT_ROWS[a.id]=a;
  // One column per thing.
  const none='<span class="m">—</span>';
  return `<tr class="link" onclick="${call('openAudit',String(a.id))}">
    <td>${friendly(a.ts)}</td>
    <td><span class="mono">${esc(a.method)}</span></td>
    <td><span class="mono">${esc(a.path)}</span></td>
    <td>${a.code?b(String(a.code),a.code>=400?'bad':'ok'):none}</td>
    <td>${a.user?esc(a.user):none}</td>
    ${withDevice?`<td>${a.device?esc(a.device):none}</td>`:''}</tr>`;
}

// Everything the trail kept about one event, including the parts the table has
// no column for: where it came from, and whatever detail the event carried.
const pretty=raw=>{
  try{return JSON.stringify(JSON.parse(raw),null,2)}catch(e){return raw}
};

// Everything the trail kept about one event, and everything means every column:
// the list shows the few worth scanning, and this is where the rest of them
// are.
function auditModal(a){
  const none='<span class="m">—</span>';
  // The same shape as every other record's dialog: one panel of facts, and the
  // body under it where it has room.
  return modal({title:esc(a.method+' '+a.path),close:'closeAudit()',save:null,
    body:panel(
      fact('When',esc(friendly(a.ts))),
      fact('Status',a.code?b(String(a.code),a.code>=400?'bad':'ok'):none),
      fact('Actor',a.who?esc(a.who):none),
      fact('Operator',a.user?esc(a.user):none),
      fact('Device',a.device?esc(a.device):none),
      // Not sent below admin, so not shown there.
      can.admin()?fact('Seen From',a.ip?`<span class="mono">${esc(a.ip)}</span>`:none):'',
      a.body?blockRow('Payload',`<pre class="code">${esc(pretty(a.body))}</pre>`):'')});
}

const F={};
// A Segment or a Group as the console holds one.
const asNamed=g=>({id:g.id,name:g.name,
  desc:g.description||''});

// A write from a dialog: sent, then the dialog closed and everything read again,
// or the failure shown. closed(), not close_(): the draft has just been sent,
// so there is nothing left to discard. close_() asks "close without saving?"
// whenever the draft has anything in it, and harvest() fills the draft on the
// way in -- so every save answered its own question back at whoever pressed
// Save, and the record only looked unsaved. then runs after the write lands;
// what the write answered is handed back.
async function mutate(path,init,then){
  try{
    const r=await api(path,init);
    if(then)then();
    closed();await refresh();
    return r;
  }catch(e){fail(e)}
}

// Segments and Groups are one kind of record -- a name, a description and the
// Devices in it -- listed, opened and written the same way. o says what differs: which list, which lookup, the field ids,
// and the Devices tab. Answers the create, save and delete a dialog calls.
function namedSection(o){
  const {view,noun,prefix}=o;
  const Noun=noun.charAt(0).toUpperCase()+noun.slice(1);
  const mayWrite=()=>can.at(o.write);
  S[view]=()=>{
    const list=o.list();
    return listPage({view,total:TOTALS[view],
      add:mayWrite()&&{to:view+'/new',label:'Add a '+noun},
      cols:[sortTh(view,'name','Name')],
      rows:list.map(g=>`<tr class="link" onclick="${open(g.id)}">
            <td><div class="row">${esc(g.name)}</div><span class="sub">${esc(g.desc)}</span></td></tr>`)});
  };
  const details=g=>panel(
    pickRow('Name',`<input id="${prefix}Name" value="${esc(drafted(prefix+'Name',g.name))}">`),
    pickRow('Description',`<input id="${prefix}Desc" value="${esc(drafted(prefix+'Desc',g.desc))}">`));
  F[view]=id=>{
    if(id==='new'){
      if(!mayWrite())return'';
      const g=forming({id:NEW_ID(noun),name:'',desc:''});
      return modal({title:'New '+Noun,body:details(g),save:'Create',onsave:`create${Noun}()`});
    }
    const g=forming(o.get(id)); if(!g)return'';
    // The Devices in it, asked for when that tab is opened.
    const key=noun+':'+g.id;
    const at=Math.min(TAB,1);
    if(at===1)someDevices(key,{[noun+'_id']:g.id});
    const body=[
      details(g),
      someTable(key,rows=>rows.length
        ?table(['Device',o.column,'Status'],rows.map(n=>`<tr class="link"
            onclick="${go('devices/'+n.id)}"><td>${esc(n.name)}</td>
            <td>${o.cell(n)}</td><td>${statusB(n)}</td></tr>`).join(''))
        :stateLine('empty'))
    ][at];
    return modal({title:esc(g.name),tabs:['Details','Devices'],body,readOnly:!mayWrite(),
      onsave:call('save'+Noun,g.id),
      danger:mayWrite()?btn('Delete','d',call('delete'+Noun,g.id),'','Delete this '+noun):'',
      save:at===1?null:'Save'});
  };
  return {
    // Every tab, not the one that happened to be showing: harvest() has just
    // put the others into the draft and this reads them back out.
    create:()=>{
      harvest();
      const body={...DRAFT,name:DRAFT.name||'Untitled'};
      return mutate(`/${view}`,{method:'POST',body});
    },
    save:id=>{harvest();return mutate(`/${view}/${id}`,{method:'PATCH',body:{...DRAFT}})},
    remove:id=>mutate(`/${view}/${id}`,{method:'DELETE'}),
  };
}

const refresh=refreshAll;

let NEW_CODE=null;
// The dialogs that make a code and wait for its Device.
const ADDING=['devices/new'];

const boxVal=id=>{const el=document.getElementById(id);return el?el.value:undefined};

function reading(view){
  READING=true;
  try{return S[view]()}
  catch(e){return page('','')}
  finally{READING=false}
}

function paint(app,view,content,form){
  const parts=['pageTools','pageBody','pageSide'];
  const fresh=document.createElement('div');
  fresh.innerHTML=content;
  // The menu is the role's, so another role draws the shell again as a new view
  // does.
  const key=view+'|'+ROLE();
  const same=app.dataset.view===key&&['pageTools','pageBody'].every(id=>document.getElementById(id))&&
    parts.every(id=>!document.getElementById(id)===!fresh.querySelector('#'+id));
  if(!same){
    app.innerHTML=shell(view,content);
    app.dataset.view=key;
    // The page's own places go in the menu, after the console's.
    const side=app.querySelector('.page #pageSide'),aside=app.querySelector('aside');
    if(side)aside.append(side);
    aside.classList.toggle('two',!!side);
    // The tab shown is in sight, on a phone where the tabs scroll sideways.
    const tab=app.querySelector('.ptabs a.on');
    if(tab)tab.parentElement.scrollLeft=tab.offsetLeft-tab.parentElement.offsetLeft-16;
  }else{
    for(const id of parts){
      const now=document.getElementById(id),next=fresh.querySelector('#'+id);
      if(now&&now.innerHTML!==next.innerHTML)now.innerHTML=next.innerHTML;
    }
  }
  // The same for the account initials: the page is drawn before readMe.
  const av=app.querySelector('a.av'),mine=initials(ME_USER&&(personName(ME_USER)||ME_USER.email));
  if(av&&av.textContent!==mine)av.textContent=mine;
  app.querySelectorAll(':scope>dialog').forEach(d=>d.remove());
  if(form)app.insertAdjacentHTML('beforeend',form);
}

let LAST='',BOOTING=true;
// The last page drawn with everything it needed, kept for redrawing while the
// next page of it is read.
let SHOWN={view:'',content:''};
// Which dialog this is, and on which tab: its title and the tab in front.
const dialogKey=d=>((d.querySelector('.mhead h2')||{}).textContent||'')+'|'+
  ((d.querySelector('.tab.on')||{}).textContent||'');

function render(){
  const h=routePath().split('?')[0],view=currentView(),
    arg=h.split('/')[0]===view?h.split('/')[1]:undefined;
  const app=document.getElementById('app');

  if(!ME_USER){
    // Before anybody is known, the shell alone, with nothing in the page:
    // which buttons a page has depends on the role, and the role is not known
    // yet.
    if(BOOTING){paint(app,VIEW,'','');document.body.style.overflow='';return}
    location.replace('/login');return;
  }

  // Signed in with no role: an account that is not a member.
  if(!ROLE()){
    app.innerHTML=`<div class="pub"><div class="card">
      <h2>Not a member.</h2>
      <div class="row">${btn('Sign Out','','signOut()')}</div>
    </div></div>`+(ASK?askModal(ASK):'');
    app.querySelectorAll('dialog').forEach(dlg=>{if(!dlg.open)dlg.showModal()});
    document.body.style.overflow='';bar();return;
  }

  // Opening and closing a row stays on the same view, and where the list was.
  if(LAST!==view+'/'+(arg||'')&&!arg){TAB=0;DIALOG_PAGE=1}
  LAST=view+'/'+(arg||'');
  // Known to be below admin: an admin's page is not opened, and nothing of it
  // is asked for. Known to be Limited, only the pages a Limited member has.
  // Either way Devices is shown instead.
  if(ADMIN_ONLY.includes(VIEW)&&!can.admin()||can.limited()&&!LIMITED_PAGES.includes(VIEW)||!tabSeen(VIEW)){
    redirectTo('devices');return}

  // Another Segment picked: its Devices are read.
  if(VIEW==='devices'&&LOADED.has('devices')&&DEVICES_SEGMENT!==devicesSegment())
    invalidate('devices','now');
  // The one Device a screen is open on, read on its own.
  const onDevices=VIEW==='devices';
  const only=onDevices&&arg&&arg!=='new'?arg:'';
  if(only&&!N(only))deviceOne(only);
  // The pickers' lists are loaded where a dialog offers them, and nowhere
  // else: a table reads each name off its own resolved row. A Device's screen
  // and Add offer the Policies and Groups; a member's dialog the Segments and
  // Policies.
  const picking=can.limited()?[]:onDevices&&arg?['policies','groups']:VIEW==='members'&&arg?['segments','policies']:[];
  const needs=needsOf(VIEW).concat(picking);
  const waiting=needs.filter(k=>!LOADED.has(k));

  let content,form='';
  if(waiting.length){
    // Another page of a list, or the same list narrowed, keeps the rows on
    // screen until the new ones land: the bar at the top says it is reading,
    // and nothing else on the page changes meanwhile.
    content=SHOWN.view===VIEW?SHOWN.content:reading(VIEW);
    fetchKeys(needs).then(render,fail);
  }else{
    try{
      form=arg&&F[VIEW]?F[VIEW](arg):'';
      content=ackRefused('settings',SETTINGS_ROW)
        ? `<div class="page">${ackWall('settings',SETTINGS_ROW,'ViewScale')}</div>`
        : S[VIEW]();
      SHOWN={view:VIEW,content};
    }catch(e){
      content=`<div class="empty"><b>This Screen Failed to Draw</b>${esc(e.message)}</div>`;
      form='';
    }
  }
  const had=document.activeElement;
  const focused=had&&had.id&&('value' in had)?{
    id:had.id,at:had.selectionStart,to:had.selectionEnd,
  }:null;

  // A redraw of the same list keeps where it was scrolled inside itself.
  const box=listBox(),kept=box?{t:box.scrollTop,l:box.scrollLeft}:null;
  // So does an open dialog, while it is the same dialog on the same tab:
  // choosing something in it redraws it, and that is not a reason to go back
  // to its top. Another dialog, or another tab, starts at the top.
  const scrolled=new Map([...app.querySelectorAll('dialog[open]')]
    .map(d=>[dialogKey(d),(d.querySelector('.mbody')||{}).scrollTop||0]).filter(([,t])=>t));
  paint(app,VIEW,content,form);
  if(kept){const again=listBox();if(again){again.scrollTop=kept.t;again.scrollLeft=kept.l}}

  if(PROFILE_SHOWN)app.insertAdjacentHTML('beforeend',profileModal());
  if(AUDIT_SHOWN)app.insertAdjacentHTML('beforeend',auditModal(AUDIT_SHOWN));
  if(ASK)app.insertAdjacentHTML('beforeend',askModal(ASK));
  app.querySelectorAll('dialog').forEach((dlg)=>{if(!dlg.open)dlg.showModal()});
  // After showModal, which moves focus to the dialog's first field: a dialog
  // redrawn while somebody types in it keeps them in the field they were in.
  if(focused){
    const again=document.getElementById(focused.id);
    if(again){
      again.focus();
      try{again.setSelectionRange(focused.at,focused.to)}catch(e){}
    }
  }
  showChosenTab(app);
  copyable(app);
  placeSuggests();
  app.querySelectorAll('dialog').forEach(d=>{
    const t=scrolled.get(dialogKey(d)),body=d.querySelector('.mbody');
    if(t&&body)body.scrollTop=t;
  });

  document.title='ViewScale';
  paintBars();

  const shown=form&&onDevices&&arg&&arg!=='new'?arg:'';
  const onDevice=!!shown;
  if(onDevice&&TAB===3)deviceAudit(shown);
  bar();
  // A list drawn with its rows goes back to where this entry was scrolled to,
  // once.
  if(!form&&SCROLL_BACK&&!waiting.length){
    const box=listBox();
    if(box){box.scrollTop=SCROLL_BACK.t;box.scrollLeft=SCROLL_BACK.l}
    window.scrollTo(0,SCROLL_BACK.y);SCROLL_BACK=null;
  }
  document.body.style.overflow=form?'hidden':'';
}

// A search's results sit under its box, over whatever follows (.suggest):
// placed again as anything scrolls or the window resizes, and above the box
// where there is no room under it.
function placeSuggests(){
  for(const list of document.querySelectorAll('.suggest')){
    const box=list.parentElement.querySelector('input:not([type=hidden])');
    if(!box)continue;
    const r=box.getBoundingClientRect(),room=innerHeight-r.bottom-8;
    list.style.left=r.left+'px';list.style.width=r.width+'px';
    list.style.maxHeight=Math.min(240,Math.max(room,r.top-8))+'px';
    if(room>=Math.min(240,list.scrollHeight)||room>=r.top){list.style.top=(r.bottom+4)+'px';list.style.bottom=''}
    else{list.style.bottom=(innerHeight-r.top+4)+'px';list.style.top=''}
  }
}
addEventListener('scroll',placeSuggests,{passive:true,capture:true});
addEventListener('resize',placeSuggests);

async function goPage(p){
  PAGE=p;
  served(VIEW);
  syncRoute();
  render();window.scrollTo(0,0);
  const box=listBox();if(box)box.scrollTop=0;
}

// A page the browser kept and shows again on Back -- from the Connect page, or
// anywhere -- is the list as it was left, narrowed and scrolled the same, with
// every row asked for again.
window.addEventListener('pageshow',e=>{if(e.persisted&&ME_USER){NEW_CODE=null;refreshAll()}});

async function start(){

  VIEW=currentView();
  readRoute();
  if(ROUTE_PAGE.view===VIEW)PAGE=ROUTE_PAGE.page;
  ROUTE_WAS=routePath();
  render();

  try{
    // Who this is, their role, and what the console needs to draw itself.
    // Only the app server saying so (401) is signed out. A request cut short by
    // a reload, a rate limit or a proxy's error is not, and never sends
    // anybody to sign in again.
    const r=await fetch('/api/me').catch(()=>null);
    if(!r)return;
    if(r.status===401){BOOTING=false;ME_USER=null;render();return}
    const body=await r.json().catch(()=>({}));
    if(!r.ok)throw new Error(body.error||`HTTP ${r.status} ${r.statusText}.`);
    const fresh={...body,id:body.user_id};
    BOOTING=false;
    ME_USER=fresh;
    users[fresh.id]={name:personName(fresh)||fresh.email||'',
      email:fresh.email||''};
    render();
    // The address of a dialog opens it.
    const own=routePath().split(/[/?]/)[0];
    if(own==='profile')openProfile();
  }catch(e){
    document.getElementById('app').innerHTML=
      `<div class="pub"><div class="card"><pre class="code">${esc(e.message)}</pre>
        <div class="row">${btn('Reload','','location.reload()')}</div></div></div>`;
  }
}

// The address moved within this document: goTo, or Back and Forward over what
// goTo left.
let ROUTE_WAS='';
function routeChanged(){
  // Another tab: its own view, starting on its first page with nothing drafted.
  const now=currentView();
  if(now!==VIEW){
    // The Policies, Segments and Groups lists are a page of ten on their own
    // page and whole everywhere else, so moving to or from one reads it again.
    if([VIEW,now].some(v=>['policy','segments','groups'].includes(v)))invalidate('policies','segments','groups');
    VIEW=now;TAB=0;PAGE=1;dropDraft();OURS=''}
  if(hereNow()!==OURS){
    readRoute();invalidate('audit');
    SCROLL_BACK=scrolledTo();
    // Back and forward between two pages of the same list.
    if(ROUTE_PAGE.view===VIEW&&currentView()===VIEW&&PAGE!==ROUTE_PAGE.page){PAGE=ROUTE_PAGE.page;served(VIEW)}
  }
  // Add arrived at from anywhere else is a new code: the last one, joined or
  // not, is not shown again -- back from its Device's Connect page included.
  const adding=r=>ADDING.includes(r.split('?')[0]);
  if(!adding(routePath())||!adding(ROUTE_WAS))NEW_CODE=null;
  ROUTE_WAS=routePath();
  render();
}
window.addEventListener('popstate',routeChanged);

// A page's own script comes after this one, so the console starts once every
// script has run.
document.addEventListener('DOMContentLoaded',start);
