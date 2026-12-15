/* The devices section of the console. */


function segmentChanged(view,segmentId){
  narrowed(view).segment=segmentId;
  PAGE=1;
  served(view);
  // The Action Devices' sessions are the Segment's too.
  invalidate('now');
  syncRoute();
  render();
}
const segmentPicker=view=>{
  // A Limited member reads no Segment list, so narrows by none.
  if(can.limited())return '';
  if(!LOADED.has('segments'))return readingPick('Filter by Segment');
  const segments=SEGMENTS;
  if(!segments.length)return '';
  const now=devicesSegment();
  return `<select aria-label="Filter by Segment"
    onchange="segmentChanged(${literal(view)},this.value)">
    ${pickOptions(segments,now)}
  </select>`;
};

// A page of a Segment's Devices, narrowed, searched, sorted and paged by the
// app server. A personal Device is in no Segment, so never among them.
const deviceCols=view=>[sortTh(view,'name','Name'),
  'Connections',
  sortTh(view,'policy_name','Policy'),
  sortTh(view,'group_name','Group'),
  ''];
// What a Device is: its operating system, or a Jump Device and how it is
// reached. Its line under the name is where it is, the same for either: the
// hostname it reported, or a Jump Device's IP or hostname.
const whereLine=n=>esc(n.protocol?n.address:n.host);
const deviceRow=n=>`<tr class="link" onclick="${open(n.id)}">
    <td><div class="row">${dot(n)}${esc(n.name)}</div><span class="sub">${whereLine(n)}</span></td>
    <td>${connChips(n)}</td>
    <td>${n.compliant
      ?b(esc(n.policyName))
      :`<span class="b bad" title="Out of compliance: this Device is not running the Policy it was assigned.">${I.warn}${esc(n.policyName)}</span>`}</td>
    <td>${n.groupName?b(esc(n.groupName)):'<span class="m">-</span>'}</td>
    <td class="end pin"><a class="btn p" href="${connectUrl(n.id)}" onclick="event.stopPropagation()">Connect</a></td></tr>`;
// Action Devices, the yellow table: what this person reaches for now rather than for good -- a
// Device shared with them while its host is on, whatever Segment it is in, or
// a temporary session in the Segment shown -- over the list, and gone when
// there is none. The list under it leaves those out.
// A session opens as any Device in the Segment does; a share opens nothing
// but its Connect page, since an invite is not its record. Each row also says
// no: End for a session, to whoever may end one, and Decline for an
// invite, which ends it for the member invited.
const nowRow=n=>`<tr${n.session?` class="link" onclick="${open(n.id)}"`:''}>
    <td><div class="row">${dot(n)}${esc(n.name)}</div></td>
    <td>${n.session?'Temporary':'Invite'}</td>
    <td class="end pin" onclick="event.stopPropagation()"><div class="row">${n.session
      ?(can.edit()?btn('End','d',call('endNowSession',n.id)):'')
      :btn('Decline','d',call('declineInvite',n.id))}
      <a class="btn p" href="${connectUrl(n.id)}">Connect</a></div></td></tr>`;
function endNowSession(id){
  const n=N(id);if(!n)return;
  deleteDevice(n,{then:async()=>{invalidate('now');await refresh()}});
}
// Decline is the invited member ending their own open invite on the Device.
async function declineInvite(id){
  try{
    const r=await api(`/devices/${id}/invites?`+qs({ended_at:null,user_id:ME()}));
    for(const v of r.invites)await api(`/devices/${id}/invites/${v.id}`,{method:'DELETE'});
  }catch(e){return fail(e)}
  invalidate('now');
  await refresh();
}
const nowTable=()=>!NOW_DEVICES.length?''
  :table(['Action Devices','Kind',''],NOW_DEVICES.map(nowRow).join(''),'now');

S.devices=()=>{
  const inSegment=devicesSegment();
  const gate=G(inSegment);
  if(gate&&ackRefused('segment',gate.id)){
    return page('',
      nowTable()+ackWall('segment',gate.id,gate.name));
  }
  return listPage({view:'devices',total:TOTALS.devices,
    tools:segmentPicker('devices'),
    add:can.edit()&&{to:'devices/new',label:'Add a device'},
    above:nowTable(),
    cols:deviceCols('devices'),rows:devices.map(deviceRow)});
};

// The Personal tab: this person's own Devices, in no Segment and reached by
// nobody else. One is made personal by Install, on its Connect page. Add is
// the Devices tab's own, as a row opens its Device there.
S.personal=()=>listPage({view:'personal',total:TOTALS.personal,
  add:can.edit()&&{to:'devices/new',label:'Add a device'},
  cols:[sortTh('personal','name','Name'),'Connections',''],
  rows:PERSONAL.map(n=>`<tr class="link" onclick="${call('goTo','devices/'+n.id)}">
    <td><div class="row">${dot(n)}${esc(n.name)}</div><span class="sub">${whereLine(n)}</span></td>
    <td>${connChips(n)}</td>
    <td class="end pin"><a class="btn p" href="${connectUrl(n.id)}" onclick="event.stopPropagation()">Connect</a></td></tr>`)});

// The Permanent Codes tab: the permanent codes. Each installs any number of
// Devices into its Segment, on its Policy, and never expires; a temporary
// code is made by Add on the Devices tab. Made and revoked here, a Power
// User's and up, naming any Policy they were given. A row opens the code,
// shown as Add Device shows one, with Revoke.
S.codes=()=>{
  const list=CODES.length
    ?table(['Code','Segment','Policy'],CODES.map(c=>`<tr class="link" onclick="${open(c.code)}">
        <td><span class="mono">${esc(codeShown(c.code))}</span></td>
        <td>${c.segment?esc(c.segment.name):'<span class="m">-</span>'}</td>
        <td>${c.policy?esc(c.policy.name):'<span class="m">-</span>'}</td></tr>`).join(''))
    :stateLine('empty');
  return page(`<span class="right">${btn('Add','p',go('codes/new'),'','Add a permanent code')}</span>`,list);
};
// Add opens a dialog for the new code's Segment and Policy, the Segment the
// Devices page is on to start with.
// What is picked is kept here, so a redraw -- a refusal shown over it -- does
// not put both pickers back.
let PERMANENT=null;
const permanentSet=(key,value)=>{if(PERMANENT)PERMANENT[key]=value};
function closePermanent(){PERMANENT=null;close_()}
// The code and its Join Page as Add Device shows them, under the Segment and
// Policy it seats Devices in.
const joinPage=code=>field('Join Page',`<div class="code" data-copy="${esc(location.origin)}/join?code=${esc(code)}"><span><span class="m">${esc(location.protocol)}//</span>${esc(location.host)}/join</span></div>`);
const permanentShown=c=>modal({title:'Permanent Code',size:'medium',save:null,
  danger:can.power()?btn('Revoke','d',call('revokeCode',c.code)):'',
  body:panel(
    fact('Segment',c.segment?esc(c.segment.name):'<span class="m">-</span>'),
    fact('Policy',c.policy?esc(c.policy.name):'<span class="m">-</span>'))
    +field('Code',`<div class="code big">${esc(codeShown(c.code))}</div>`)+joinPage(c.code)});
F.codes=id=>{
  if(id!=='new'){
    const shown=CODES.find(x=>String(x.code)===String(id));
    return shown?permanentShown(shown):'';
  }
  if(!can.power())return'';
  const offered=nameablePolicies();
  if(!PERMANENT)PERMANENT={segment:devicesSegment()||'',policy:''};
  const c=PERMANENT;
  if(!SEGMENTS.some(x=>x.id===c.segment))c.segment=SEGMENTS.length?SEGMENTS[0].id:'';
  if(!offered.some(x=>x.id===c.policy))c.policy=offered.length?offered[0].id:'';
  return modal({title:'Add Permanent Code',size:'medium',save:'Add',onsave:'addPermanentCode()',close:'closePermanent()',body:panel(
    pickRow('Segment',`<select onchange="permanentSet('segment',this.value)">${pickOptions(SEGMENTS,c.segment)}</select>`),
    pickRow('Policy',`<select onchange="permanentSet('policy',this.value)">${pickOptions(offered,c.policy)}</select>`))});
};
async function addPermanentCode(){
  const c=PERMANENT;
  if(!c)return;
  try{
    await api('/join-codes',{method:'POST',
      body:{kind:'permanent',segment_id:c.segment||undefined,policy_id:c.policy||undefined}});
    PERMANENT=null;closed();await refresh();
  }catch(e){fail(e)}
}
function revokeCode(code){
  ask({title:'Revoke This Code?',body:'Devices that joined with it stay.',ok:'Revoke',danger:true,go:async()=>{
    try{await api(`/join-codes/${encodeURIComponent(code)}`,{method:'DELETE'});closed();await refresh()}
    catch(e){fail(e)}
  }});
}

// The Settings tab: whether members may install Devices of their own and how
// many, and when an offline one is deleted. 0 is none: no most, never
// deleted.
S.devicesettings=()=>{
  const st=SETTINGS,off=!can.admin();
  return settingsPage('devicesettings',!off,namedPanel('Personal Devices',
      `<label class="check"><input type="checkbox" id="setPersonalDevices" ${st.personalDevices?'checked':''} ${off?'disabled':''}><span>Enabled</span></label>`,
      pickRow('Max Per Member',numberField('setPersonalLimit',st.personalLimit,0,10000,off)))
    +namedPanel('Inactive Devices',
      pickRow('Delete After Days Offline',numberField('setDeleteDays',st.deleteDays,0,3650,off))),
    'saveDeviceSettings()');
};
function saveDeviceSettings(){
  saveSettings('devicesettings',{
    personal_devices:{enabled:document.getElementById('setPersonalDevices').checked,limit:Number(val('setPersonalLimit'))},
    delete_inactive_days:Number(val('setDeleteDays'))});
}

// A list of Policy ids as choices, each shown by its Policy's name.
const POLICY_IDS={value:x=>x,label:x=>(P(x)||{name:'?'}).name};
// The Connect page is its own page, named by the Device.
const connectUrl=id=>`/connect/${encodeURIComponent(id)}`;

// A Device's own instructions, read when their tab is opened.
const DEVICE_SAID={};
const deviceSaid=id=>DEVICE_SAID[id]||{};
const readDeviceSaid=id=>lazy(DEVICE_SAID,id,async()=>{
  const r=await api('/instructions?'+qs({device_id:id}));
  return r.instructions.find(x=>x.id===id)||{};
});

F.devices=id=>{
  if(id==='new'){
    if(!can.edit())return'';
    const code=NEW_CODE;
    // The code names the Segment the page is on and the Policy picked here:
    // a temporary code starts a session there, which is installed from its
    // Connect page. The Policy is the one last picked in this browser while
    // it is still offered, else the first, so the code is made straight away;
    // picking another makes a new code. A permanent code is made on the Join
    // Codes tab.
    const inSegment=G(devicesSegment());
    // A Jump Device is a power user's to add, from a link under the code.
    if(can.power()&&ADD_TYPE==='jump_device')return jumpDeviceAdd();
    // The link sits in the footer, apart from the code it is not about.
    const more=can.power()?`<a class="link" href="#" onclick="event.preventDefault();addType('jump_device')">Or add a Web, SSH or RDP device via a Jump Server</a>`:'';
    const title=inSegment?`Add Device - ${esc(inSegment.name)}`:'Add Device';
    if(!LOADED.has('policies'))
      return modal({title,save:null,size:'medium',danger:more,body:pickRow('Policy',readingPick('Policy'))});
    const offered=nameablePolicies();
    if(!offered.length)
      return modal({title,save:null,size:'medium',danger:more,body:`<div class="empty"><b>No Policy given.</b></div>`});
    if(!offered.some(p=>p.id===ADD_POLICY)){
      const last=store.get(ADD_POLICY_KEY);
      ADD_POLICY=(offered.find(p=>p.id===last)||offered[0]).id;
    }
    const policy=pickRow('Policy',`<select id="adPolicy" onchange="addPolicy(this.value)">${pickOptions(offered,ADD_POLICY)}</select>`);
    const waitbox=words=>`<div class="wait">${words}</div>`;
    if(!code){
      if(!CODE_ASKED){CODE_ASKED=true;newCode()}
      return modal({title,save:null,size:'medium',danger:more,
        body:`${policy}${waitbox('Making a code…')}`});
    }
    const joined=code.joined;
    // The join page's address, this server's own /join:
    // said or typed on the computer joining, with the scheme muted. Copy gives
    // the whole /join link, with the code in it.
    // The code is spent once a Device joins with it. The dialog is then about
    // that Device alone: where it went, Close and Connect. Connect leaves the
    // list behind it, not this dialog: back from the Device lands on the list,
    // rather than on a dialog that makes a new code.
    if(joined){
      const on=P(ADD_POLICY);
      return modal({title,save:null,size:'medium',
        danger:`<div class="right">${btn('Close','','close_()')}<a class="btn p" href="${connectUrl(joined.id)}"
          onclick="history.replaceState(null,'',addressOf(VIEW))">Connect</a></div>`,
        body:`<div class="joinedbox"><span class="ok">${I.check}</span><b>Joined: ${esc(joined.name)}.</b>
          <span class="m">${[inSegment&&inSegment.name,on&&on.name].filter(Boolean).map(esc).join(' · ')}</span></div>`});
    }
    // Unused past its 15 minutes, a code is spent: the dialog says so, and
    // New Code makes another.
    if(code.expires_at&&NOW()>=code.expires_at)
      return modal({title,save:null,size:'medium',danger:more,body:
        `${policy}${field('Code',`<div class="code big m">${esc(codeShown(code.code))}</div>`)}<div class="wait">Expired.</div>
        <div class="row">${btn('New Code','p','newCodeAgain()')}</div>`});
    return modal({title,save:null,size:'medium',danger:more,body:
      `${policy}${field('Code',`<div class="code big">${esc(codeShown(code.code))}</div>`)}${joinPage(code.code)}${waitbox('Waiting for a Device…')}`});
  }
  const n=forming(N(id));if(!n)return'';
  // What is shown is the draft where there is one, so a change on one tab is
  // still there after a look at another.
  const policy=drafted('ndPolicy',n.policy),segment=drafted('ndSegment',n.segment),group=drafted('ndGroup',n.group);
  // A personal Device is in no Segment, and stays there.
  const personal=!n.session&&!n.segment;
  if(TAB===1)readDeviceSaid(n.id);
  const body=[
    section('General',
        pickRow('Name',`<input id="ndName" value="${esc(drafted('ndName',n.name))}">`),
        // The one assigned, and whether the Device has taken it yet. Changing
        // it is a power user's, from one of their Assignable Policies to another:
        // a Device on one they are not allowed shows it, unchangeable.
        assignablePolicies().length&&(!policy||allowedPolicy(policy))
          ?pickRow('Policy',`<span class="row">${n.compliant?'':b('Stale','warn')}<select id="ndPolicy">${policy?'':'<option value="" selected>No Policy</option>'}${pickOptions([...new Set([policy,...assignablePolicies().map(x=>x.id)])]
            .filter(Boolean),policy,POLICY_IDS)}</select></span>`)
          :fact('Policy',`<span class="row">${n.compliant?'':b('Stale','warn')}${esc(n.policyName)}</span>`),
        // A Limited member changes nothing here, and reads no list of
        // Segments or Groups to pick from: theirs are said, not offered. A
        // session moves by Install, on its Connect page.
        personal?fact('Personal','Yes')
          :can.edit()&&!n.session?pickRow('Segment',`<select id="ndSegment">${pickOptions(SEGMENTS,segment)}</select>`)
          :fact('Segment',n.segmentName?esc(n.segmentName):'<span class="m">-</span>'),
        can.edit()?pickRow('Group',groupPicker(n,group))
          :fact('Group',n.groupName?esc(n.groupName):'<span class="m">-</span>'),
    )
    // Under it, one section a connection, in the order they are listed: its
    // own state, when it was last reached and where it is. The daemon's is
    // where the computer it runs on is said.
    +n.connections.map(c=>section(esc(c.name),
      fact('Status',`<span class="row">${dot(c)}${esc(statusSince(c))}</span>`),
      fact('Accessed',stamp(c.accessed)),
      ...(c.protocol==='daemon'?[
        fact('Hostname',esc(n.host)),
        fact('Local IPs',n.localIps.length?esc(n.localIps.join(', ')):'<span class="m">-</span>'),
        fact('OS',osi(n)),
        fact('ViewScale Daemon',esc(n.ver))]
      :[fact('Address',`<span class="mono">${esc(connWhere(c))}</span>`)]))).join(''),
    // Instructions are read before anything is done; notes are kept for
    // whoever comes next. Each tab has people's and agents' side by side.
    lazyView(DEVICE_SAID[n.id],said=>panel(
      instruction('Instructions for People','ndPersonInstruction',drafted('ndPersonInstruction',said.person_instruction),6),
      instruction('Instructions for Agents','ndAgentInstruction',drafted('ndAgentInstruction',said.agent_instruction),6))),
    panel(
      blockRow('Notes for People',
        `<textarea id="ndNotes" rows="8">${esc(drafted('ndNotes',n.notes))}</textarea>`),
      instruction('Notes for Agents','ndAgentNotes',drafted('ndAgentNotes',n.agentNotes),8)),
    lazyView(DEVICE_AUDIT[id],trail=>trail.rows.length
        ?table(['When','Method','Path','Status','Operator'],trail.rows.map(a=>auditRow(a,false)).join(''))+dialogPager(trailPages(trail))
        :stateLine('empty'),
      {failed:e=>`<div class="empty"><b>Could Not Read This Device's Audit</b>${esc(e)}</div>`})
  ][Math.min(TAB,3)];
  // A Limited member reads it all and changes none of it. The Audit tab is
  // left out of that, so its pager still turns.
  return modal({title:`${dot(n)}${esc(n.name)}`,
    tabs:['Details','Instructions','Notes','Audit'],body,
    readOnly:!can.edit()&&TAB<3,
    onsave:call('saveDevice',n.id),
    danger:!can.edit()?'':btn(deletes(n),'d',call('removeDevice',n.id)),
    save:TAB<3&&can.edit()?'Save':null});
};
// Which kind of Device the Add dialog is adding. Installed is a join code, as
// it always was; a Jump Device is one reached through an Installed Device. The
// dialog opens on Installed whenever it is opened again.
let ADD_TYPE='installed';
function addType(type){ADD_TYPE=type;JUMP_DEVICE=null;render()}
function closeJumpDevice(){ADD_TYPE='installed';JUMP_DEVICE=null;JUMP_SERVER_FOUND=null;close_()}

// What has been typed and picked, kept here rather than in the page: every draw
// builds the dialog again -- the code arriving, a refusal shown over it -- and
// took it all back to empty and SSH.
let JUMP_DEVICE=null;
const jumpDeviceSet=(key,value)=>{if(JUMP_DEVICE)JUMP_DEVICE[key]=value};
// A Device's Group is searched for, as its Jump Server is: there can be
// hundreds. The box holds the name, ndGroup the id the draft and Save read;
// emptying the box is No Group.
let GROUP_PICK={id:'',q:null,name:'',found:null,typing:null};
function groupPicker(n,group){
  const g=GROUP_PICK.id===n.id?GROUP_PICK:(GROUP_PICK={id:n.id,q:null,name:'',found:null,typing:null});
  const name=g.q!==null?g.q:group===n.group?n.groupName||'':(R(group)||{}).name||g.name;
  const q=(g.q||'').trim(),found=q&&g.found&&g.found.q===q?g.found.rows:null;
  const choices=found?`<div class="suggest" role="listbox">${found.map(r=>`<button type="button" role="option"
      onmousedown="event.preventDefault()" onclick="groupChosen(${literal(r.id)})">${esc(r.name)}</button>`).join('')
      ||'<span class="m">None found.</span>'}</div>`:'';
  return `<span class="suggestbox"><input type="hidden" id="ndGroup" value="${esc(group||'')}"><input id="ndGroupQuery"
    autocomplete="off" spellcheck="false" placeholder="No Group" value="${esc(name)}" oninput="groupSearch(this.value)">${choices}</span>`;
}
// No Group is the record's own none, null or empty, so clearing a Device
// that has none drafts no change.
const groupDraft=id=>draft('ndGroup',id||(FORM_REC&&!FORM_REC.group?FORM_REC.group:''));
function groupSearch(value){
  const g=GROUP_PICK;
  // What else was typed is kept first: each redraw below draws the dialog
  // from the draft. Typing again lets go of the Group chosen.
  harvest();
  g.q=value;g.name='';groupDraft('');
  clearTimeout(g.typing);
  const q=value.trim();
  if(!q){g.found=null;render();return}
  g.typing=setTimeout(async()=>{
    let rows=[];
    try{rows=(await api('/groups?'+qs({q,sort:'name',limit:20}))).groups}catch(e){}
    if(GROUP_PICK!==g||(g.q||'').trim()!==q)return;
    g.found={q,rows:rows.map(r=>({id:r.id,name:r.name}))};
    harvest();groupDraft('');render();
  },250);
}
function groupChosen(id){
  const g=GROUP_PICK;if(!g.found)return;
  const r=g.found.rows.find(x=>x.id===id);if(!r)return;
  harvest();
  g.q=null;g.name=r.name;g.found=null;groupDraft(r.id);
  render();
}

// The Jump Server is searched for, not picked from a list: there can be
// hundreds. Only the Devices whose Policy lets them carry a Jump Device are
// found, so nothing offered is refused on Add.
let JUMP_SERVER_FOUND=null,JUMP_SERVER_TYPING=null;
function jumpServerSearch(value){
  const a=JUMP_DEVICE;if(!a)return;
  // Typing again lets go of the one chosen: the box holds its name.
  a.jumpServerQ=value;a.jumpServer='';a.jumpServerName='';
  clearTimeout(JUMP_SERVER_TYPING);
  const q=value.trim();
  if(!q){JUMP_SERVER_FOUND=null;render();return}
  JUMP_SERVER_TYPING=setTimeout(async()=>{
    let rows=[];
    try{rows=(await api('/devices?'+qs({q,jump_server:true,sort:'name',limit:20}))).devices}catch(e){}
    if(JUMP_DEVICE&&JUMP_DEVICE.jumpServerQ.trim()===q)JUMP_SERVER_FOUND={q,rows:rows.map(n=>({id:n.id,name:n.name,policy:n.policy_id}))};
    render();
  },250);
}
// Choosing one puts its name in the box. The Policy is above it and already
// chosen, so it is left as it is.
function jumpServerChosen(id){
  const a=JUMP_DEVICE;if(!a||!JUMP_SERVER_FOUND)return;
  const n=JUMP_SERVER_FOUND.rows.find(x=>x.id===id);if(!n)return;
  a.jumpServer=n.id;a.jumpServerName=n.name;a.jumpServerQ=n.name;JUMP_SERVER_FOUND=null;
  render();
}
const jumpDeviceAdd=()=>{
  if(!JUMP_DEVICE)JUMP_DEVICE={name:'',jumpServer:'',jumpServerName:'',jumpServerQ:'',address:'',port:'',path:'',protocol:'ssh',policy:''};
  const a=JUMP_DEVICE;
  const offered=assignablePolicies();
  if(!offered.some(x=>x.id===a.policy))a.policy=offered.length?offered[0].id:'';
  const typed=(key,attrs='')=>`<input value="${esc(a[key])}" oninput="jumpDeviceSet('${key}',this.value)" ${attrs}>`;
  // What the search found, until one is chosen, as a list dropped under the
  // box: then its name is in the box and the list goes.
  const q=a.jumpServerQ.trim(),found=q&&JUMP_SERVER_FOUND&&JUMP_SERVER_FOUND.q===q?JUMP_SERVER_FOUND.rows:null;
  const choices=q&&!a.jumpServer&&found?`<div class="suggest" role="listbox">${found.map(n=>`<button type="button" role="option"
      onmousedown="event.preventDefault()" onclick="jumpServerChosen(${literal(n.id)})">${esc(n.name)}</button>`).join('')
      ||'<span class="m">None found.</span>'}</div>`:'';
  return modal({title:'Add Jump Device',size:'medium',save:'Add',onsave:'saveJumpDevice()',close:'closeJumpDevice()',
    danger:`<a class="link" href="#" onclick="event.preventDefault();addType('installed')">Back to Installed Devices</a>`,body:panel(
    pickRow('Name',typed('name','required')),
    pickRow('Protocol',`<span class="row protoport"><select onchange="jumpDeviceSet('protocol',this.value);render()">${pickOptions(Object.entries(PROTOCOL_NAME),a.protocol,PAIRS)}</select>${
      typed('port',`class="port" type="number" min="1" max="65535" aria-label="Port" title="Port" placeholder="${PROTOCOL_PORT[a.protocol]}"`)}</span>`),
    pickRow('IP or Hostname',typed('address','required spellcheck="false"')),
    ...(onPage(a.protocol)?[pickRow('Path',typed('path','spellcheck="false" placeholder="/"'))]:[]),
    pickRow('Policy',`<select onchange="jumpDeviceSet('policy',this.value)">${pickOptions(offered,a.policy)}</select>`),
    pickRow('Jump Server',`<span class="suggestbox"><input id="jumpServerQuery" autocomplete="off" spellcheck="false" placeholder="Search…"
      value="${esc(a.jumpServerQ)}" oninput="jumpServerSearch(this.value)">${choices}</span>`))});
};

async function saveJumpDevice(){
  const a=JUMP_DEVICE;
  if(!a)return;
  try{
    await api('/devices',{method:'POST',body:{name:a.name,jump_server_id:a.jumpServer,segment_id:devicesSegment()||undefined,
      address:a.address,protocol:a.protocol,port:Number(a.port)||undefined,path:onPage(a.protocol)&&a.path||undefined,policy_id:a.policy||undefined}});
    ADD_TYPE='installed';JUMP_DEVICE=null;
    await refreshAll();
    close_();
  }catch(e){fail(e)}
}

// A code made with no dialog is asked for once, however often the page draws
// while the answer is on its way.
let CODE_ASKED=false;
// The Policy Add's code names, kept in this browser for the next Add.
// Changing it makes a new code and cancels the one shown, which nothing has
// joined with yet.
const ADD_POLICY_KEY='vs.devices.add.policy';
let ADD_POLICY='';
function newCodeAgain(){NEW_CODE=null;WATCHING=null;render()}
function addPolicy(id){
  if(id===ADD_POLICY)return;
  ADD_POLICY=id;
  const was=NEW_CODE;
  NEW_CODE=null;WATCHING=null;
  if(was&&!was.joined)api(`/join-codes/${encodeURIComponent(was.code)}`,{method:'DELETE'}).catch(()=>{});
  render();
}
async function newCode(){
  // The code names the Segment the page is on, and the Policy picked. One
  // made for a Policy changed while it was on its way is cancelled, and the
  // next draw asks for another.
  const segment=devicesSegment()||undefined,policy=ADD_POLICY;
  let again=false;
  try{
    const made=await api(`/join-codes`,{method:'POST',body:{segment_id:segment,policy_id:policy}});
    if(policy!==ADD_POLICY){
      api(`/join-codes/${encodeURIComponent(made.code)}`,{method:'DELETE'}).catch(()=>{});
      again=true;return;
    }
    store.set(ADD_POLICY_KEY,policy);
    NEW_CODE=made;
    await refreshAll();
    watchJoin(NEW_CODE);
  }catch(e){fail(e);close_()}
  finally{CODE_ASKED=false;if(again)render()}
}

// The last code made here is asked about every three seconds, for an hour,
// while a page listing Devices is open: when a Device has joined with it, the
// dialog says so if it is still open, and the lists and Action Devices are
// read again. Closing the dialog does not stop it, since the computer often
// joins after; another code or another page does.
const JOIN_PAGES=['devices'];
let WATCHING=null;
async function watchJoin(code){
  WATCHING=code;
  const until=NOW()+3600;
  while(WATCHING===code&&NOW()<until&&JOIN_PAGES.includes(routePath().split(/[/?]/)[0])){
    try{
      const r=await api('/devices?'+qs({join_code:code.code,
        created_at_from:NOW()-3600,sort:'created_at',dir:'desc',limit:1}));
      const m=r.devices[0];
      if(m&&WATCHING===code&&(!code.joined||code.joined.id!==m.id)){
        code.joined={id:m.id,name:m.name};
        invalidate('devices','now');render();
      }else if(!m&&WATCHING===code&&!code.expired&&code.expires_at&&NOW()>=code.expires_at){
        code.expired=true;render();
      }
    }catch(e){}
    await new Promise(ok=>setTimeout(ok,3000));
  }
}

// Every tab's changes, not only the one showing: harvest() reads that one into
// the draft the others are already in. An empty name is no name change; '' for
// the Group takes the Device out of its Group.
async function saveDevice(id){
  harvest();
  const body={...DRAFT},said={};
  if(body.name!==undefined&&!String(body.name).trim())delete body.name;
  // Instructions have a route of their own.
  for(const f of ['person_instruction','agent_instruction'])if(f in body){said[f]=body[f];delete body[f]}
  try{
    if(Object.keys(said).length)await api(`/instructions/${id}`,{method:'PATCH',body:said});
    if(Object.keys(body).length)await api(`/devices/${id}`,{method:'PATCH',body});
    close_();await refresh();
  }catch(e){fail(e)}
}
function removeDevice(id){
  const n=N(id);if(!n)return;
  deleteDevice(n,{then:async()=>{closed();await refresh()}});
}
