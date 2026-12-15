/* The members section of the console. */

const ini=id=>initials(U(id).name)||'?';
// Roles as choices, each by the name a person reads for it.
const ROLE_CHOICES={value:x=>x,label:roleName};
// The roles a member is added as or changed to, highest first.
const ROLE_PICKS=['admin','power','operator','limited'];
// The roles an access time frame is for: an Admin and the Owner have none.
const FRAMED_ROLES=['power','operator','limited'];

// Where a member stands: Disabled wins over the time frame; outside the frame,
// Expired after its end and Scheduled before its start.
const memberState=m=>m.disabled?b('Disabled','bad')
  :m.until&&m.until<=NOW()?b('Expired','warn')
  :m.from&&m.from>NOW()?b('Scheduled')
  :b('Active','ok');

// The time frame is kept in UTC and typed and shown in this browser's own
// zone.
// Unix seconds as a datetime-local field holds them, in this zone; none is
// empty.
function localTime(t){
  if(!t)return '';
  const d=new Date(t*1000),p=n=>String(n).padStart(2,'0');
  return `${d.getFullYear()}-${p(d.getMonth()+1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}
// And back: what was typed, read in this zone, as unix seconds; empty is null.
const fromLocal=v=>{
  if(!v)return null;
  const t=new Date(v).getTime();
  return Number.isFinite(t)?Math.floor(t/1000):null;
};

S.members=()=>{
  // Active and Disabled are a query on the membership's own disabled_at, so a
  // member who is disabled is on the Disabled tab rather than nowhere.
  const rows=MEMBER_ROWS;
  // The Segments each member was given, of the ones the person looking was
  // given: below admin a member is shown only those. None is a dash. They sit
  // on one line, the first two and a count of the rest, so a row stays one
  // line high; the member's Segments tab lists them all.
  const segmentsFor=u=>{
    const all=SEGMENT_MEMBERSHIPS.filter(x=>x.user_id===u&&x.segment).map(x=>x.segment.name);
    const shown=all.slice(0,2).map(name=>b(esc(name)));
    return all.length>2?[...shown,`<span class="m" title="${esc(all.slice(2).join(', '))}">+${all.length-2}</span>`]:shown;
  };
  const dash='<span class="m">-</span>';
  const cell=m=>`<tr class="link" onclick="${open(m.id)}">
      <td><div class="row"><span class="av sm">${ini(m.id)}</span>${esc(m.name)}</div><span class="sub">${esc(m.email)}</span></td>
      <td>${b(roleName(m.role),m.role==='owner'?'acc':'')}</td>
      <td><div class="row nowrap">${(segmentsFor(m.id).length?segmentsFor(m.id):[dash]).join('')}</div></td>
      <td>${memberState(m)}</td>
      <td>${stamp(m.lastLogin)}</td></tr>`;
  // The description says what the screen is, not what a control on it is set
  // to: a toggle narrows the rows under it and nothing above them.
  const cols=[sortTh('members','name','Member'),sortTh('members','role','Role'),'Segments','Status',
    sortTh('members','last_login_at','Last Login')];
  return listPage({view:'members',total:TOTALS.members,
    // Adding is an admin's.
    tools:can.admin()?`<span class="right row">${btn('Add','p',go('members/new'),'','Add a member')}</span>`:'',
    cols,rows:rows.map(cell)});
};

// A member being added: the dialog is a member's, its record empty until Add,
// with what the app server starts a member on. Its password is made at random
// when the dialog opens, and can be typed over.
let NEW_MEMBER=null;
const newMember=()=>NEW_MEMBER||(NEW_MEMBER={id:'new',email:'',firstName:'',lastName:'',name:'',role:'operator',
  newSegments:1,newPolicies:1,from:null,until:null,disabled:false,password:randomPassword()});
function closeNewMember(){NEW_MEMBER=null;dropDraft();close_()}

F.members=id=>{
  const adding=id==='new';
  const m=forming(adding?newMember():MEMBER_ROWS.find(x=>x.id===id));if(!m)return'';
  if(adding)MEMBER_DEVICES.new=MEMBER_DEVICES.new||{rows:[]};
  const r=drafted('memRole',m.role),owner=m.role==='owner';
  // What is ticked is the draft where there is one; nothing is sent until Save.
  const ticked=(field,key,rows)=>new Set(drafted(field,memberSet(rows,key,id)).split(',').filter(Boolean));
  const mine=ticked('memSegments','segment_id',SEGMENT_MEMBERSHIPS);
  const myPolicies=ticked('memPolicies','policy_id',POLICY_MEMBERSHIPS);
  // The role as drafted, so a role changed on Details is the one the other
  // tabs speak to.
  const self=m.id===ME();
  // Who they are and what they reach are two questions, and the second one is
  // two lists that grow. Every role reaches by the same rule, and both add:
  // every Device in a Segment given, and each Device assigned on its own. A
  // Policy says what is done on a Device, never who reaches it.
  // The Owner hands the role to another member by picking Owner as theirs.
  const transfers=can.owner()&&!owner;
  // Sign-in, an Admin's: a new password and Reset 2FA.
  const security=can.admin()&&!adding;
  const setsPassword=security&&passwordSettable(m);
  const at=Math.min(TAB,security?4:3);
  // The Owner's role and membership are not changed, but what they were given
  // they change themselves.
  const edits=can.admin()&&(!owner||self);
  if(at===2&&!adding)memberDevices(id);
  // The box above a list, in a panel of its own: whether what is made later is given too.
  const later=(field,label,on)=>`<label class="check"><input type="checkbox" id="${field}"
      ${drafted(field,on)?'checked':''}><span>${label}</span></label>`;
  // Access is one line: from, then until, either one left empty for no limit.
  // Read only, it is text, as every other fact in the dialog is, rather
  // than two greyed fields.
  const access=()=>!edits?fact('Access',m.from||m.until?`${m.from?friendly(m.from):'-'} – ${m.until?friendly(m.until):'-'}`:'-'):`<div class="pick"><span>Access</span><span class="range">
      <input id="memFrom" type="datetime-local" aria-label="From" value="${esc(drafted('memFrom',localTime(m.from)))}">
      <span class="m">–</span>
      <input id="memUntil" type="datetime-local" aria-label="Until" value="${esc(drafted('memUntil',localTime(m.until)))}"></span></div>`;
  const body=[
    adding?panel(
      pickRow('Email',`<input id="memEmail" type="email" value="${esc(drafted('memEmail',m.email))}">`),
      pickRow('First Name',`<input id="memFirstName" value="${esc(drafted('memFirstName',m.firstName))}">`),
      pickRow('Last Name',`<input id="memLastName" value="${esc(drafted('memLastName',m.lastName))}">`),
      pickRow('Role',`<select id="memRole" onchange="harvest();render()">${pickOptions(ROLE_PICKS,r,ROLE_CHOICES)}</select>`),
      FRAMED_ROLES.includes(r)?access():'',
      // Through single sign-on the provider holds the password.
      signsInBy('password')?pickRow('Password',`<input id="memPassword" class="mono" autocomplete="new-password" spellcheck="false" value="${esc(drafted('memPassword',m.password))}">`):''):
    panel(
      fact('Email',esc(m.email)),
      // A name is an Admin's to change, up to their own rank.
      security?pickRow('First Name',`<input id="memFirstName" value="${esc(drafted('memFirstName',m.firstName))}">`):fact('First Name',esc(m.firstName||'-')),
      security?pickRow('Last Name',`<input id="memLastName" value="${esc(drafted('memLastName',m.lastName))}">`):fact('Last Name',esc(m.lastName||'-')),
      // Choosing a role redraws the dialog: the time frame and the second tab
      // follow it.
      // A Role nobody here can change is text too.
      owner||!edits?fact('Role',esc(roleName(r))):pickRow('Role',`<select id="memRole" onchange="harvest();render()">${pickOptions(transfers?['owner',...ROLE_PICKS]:ROLE_PICKS,r,ROLE_CHOICES)}</select>`),
      FRAMED_ROLES.includes(r)?access():'',
      fact('Last Login',stamp(m.lastLogin)),
      fact('Status',memberState(m))),
    panel(later('memNewSegments','Automatically Assign New Segments',m.newSegments))+
    panel(SEGMENTS.map(grp=>`<label class="check">
            <input type="checkbox" name="memSegment" value="${grp.id}" ${mine.has(grp.id)?'checked':''}
                   onchange="tickMember('memSegments','memSegment')">
            <span>${esc(grp.name)}</span></label>`).join('')
          ||'<div class="r"><span class="m">No Segments.</span></div>'),
    devicesTab(m),
    // The Policies they may put on a Device, at Install and on a code. Not
    // reach: that is Segments and Devices.
    panel(later('memNewPolicies','Automatically Assign New Policies',m.newPolicies))+
    panel(POLICIES.map(p=>`<label class="check">
            <input type="checkbox" name="memPolicy" value="${p.id}" ${myPolicies.has(p.id)?'checked':''}
                   onchange="tickMember('memPolicies','memPolicy')">
            <span>${esc(p.name)}</span></label>`).join('')
          ||'<div class="r"><span class="m">No Policies.</span></div>'),
    security?securityTab(m):''
  ][at];
  if(adding)return modal({title:'Add Member',tabs:['Details','Allowed Segments','Allowed Devices','Assignable Policies'],body,
    save:'Add',onsave:'addMember()',close:'closeNewMember()'});
  return modal({title:esc(m.name),tabs:['Details','Allowed Segments','Allowed Devices','Assignable Policies',...(security?['Sign-in']:[])],
    body,readOnly:!edits&&at!==4,
    // Every tab but Sign-in is a draft, sent together by Save. Sign-in's
    // acts at once: Set Password is its footer's button, Reset 2FA its row's.
    save:at===4?(setsPassword?'Set Password':null):edits?'Save':null,
    onsave:at===4?call('setMemberPassword',m.id):call('saveMember',m.id),
    danger:owner||self?'':`<div class="row">
      ${btn(m.disabled?'Enable':'Disable','',call('setDisabled',m.id,!m.disabled))}
      ${m.disabled?btn('Delete','d',call('removeMember',m.id)):''}</div>`});
};

// A member's Sign-in tab. A password is set for anybody below the Owner but
// yourself, whose own is changed on the Profile, and only while passwords are
// how people sign in. 2FA is reset for anybody, the Owner included.
// Whether people sign in by way, as /api/me lists the ways that are on.
const signsInBy=way=>(ME_USER.sign_in||[]).includes(way);
const passwordSettable=m=>m.id!==ME()&&m.role!=='owner'&&signsInBy('password');
function securityTab(m){
  return panel(
    passwordSettable(m)?pickRow('New Password','<input id="memPassword" type="password" autocomplete="new-password">')
      +pickRow('Confirm Password','<input id="memConfirmPassword" type="password" autocomplete="new-password">'):'',
    pickRow('2FA',`<span>${btn('Reset','',call('resetTwoFactor',m.id))}</span>`));
}
// Their Sessions end, so the new password is the one they sign in with next.
async function setMemberPassword(id){
  const password=val('memPassword');
  if(password!==val('memConfirmPassword')){fail(new Error('Passwords do not match.'));return}
  try{
    await api(`/members/${id}`,{method:'PATCH',body:{password}});
    // Done, the fields empty again: nothing else is said.
    for(const f of ['memPassword','memConfirmPassword'])document.getElementById(f).value='';
  }catch(e){fail(e)}
}

// A member's Devices tab: the Devices assigned to them. The ones assigned are
// picked out when the tab opens, from the Devices read with who each is
// assigned to; the others are found by name as the search is
// typed, a page at a time from the app server. Ticking drafts, as the Segments tab
// does, and Save sends it.
const MEMBER_DEVICES={};
// Every Device's name the tab has been told, so one ticked from a search is
// still named once the search is cleared.
const DEVICE_NAMES={};
let DEVICE_SEARCH='',DEVICE_FOUND=null,DEVICE_TYPING=null,DEVICE_FOR='';
const memberDevices=id=>lazy(MEMBER_DEVICES,id,async()=>{
  const m=(await api(`/members?`+qs({user_id:id,resolve:true}))).members[0]||{};
  const named=new Map((m.devices||[]).map(d=>[d.id,d.name]));
  for(const x of m.device_ids||[])DEVICE_NAMES[x]=named.get(x)||x;
  return {rows:m.device_ids||[]};
});
// The ones listed for them, as a set drafted the way the others are.
const listedOf=id=>((MEMBER_DEVICES[id]||{}).rows||[]).slice().sort().join(',');
function devicesTab(m){
  // Another member's dialog starts with no search.
  if(DEVICE_FOR!==m.id){DEVICE_FOR=m.id;DEVICE_SEARCH='';DEVICE_FOUND=null}
  return lazyView(MEMBER_DEVICES[m.id],()=>{
    const ticked=new Set(drafted('memDevices',listedOf(m.id)).split(',').filter(Boolean));
    const q=DEVICE_SEARCH.trim();
    const found=q&&DEVICE_FOUND&&DEVICE_FOUND.q===q?DEVICE_FOUND:null;
    // With a search, what it found; without, what is ticked.
    const ids=q?(found?found.ids:null):[...ticked].sort((a,b)=>(DEVICE_NAMES[a]||a).localeCompare(DEVICE_NAMES[b]||b));
    const rows=!ids?stateLine('reading')
      :ids.map(x=>`<label class="check">
            <input type="checkbox" value="${esc(x)}" ${ticked.has(x)?'checked':''} onchange="tickDevice(this)">
            <span>${esc(DEVICE_NAMES[x]||x)}</span></label>`).join('')
        ||(q?'<div class="r"><span class="m">None found.</span></div>':'');
    return panel(pickRow('Device',`<input id="memDeviceSearch" autocomplete="off" spellcheck="false" placeholder="Search…"
        value="${esc(DEVICE_SEARCH)}" oninput="searchDevices(this.value)">`),rows);
  });
}
// The Devices named like the search, asked for once the typing stops: live
// ones, a personal one included.
function searchDevices(value){
  DEVICE_SEARCH=value;
  clearTimeout(DEVICE_TYPING);
  const q=value.trim();
  if(!q){DEVICE_FOUND=null;render();return}
  DEVICE_TYPING=setTimeout(async()=>{
    try{
      const r=await api(`/devices?`+qs({q,sort:'name',limit:20}));
      for(const n of r.devices)DEVICE_NAMES[n.id]=n.name;
      if(DEVICE_SEARCH.trim()===q)DEVICE_FOUND={q,ids:r.devices.map(n=>n.id)};
    }catch(e){if(DEVICE_SEARCH.trim()===q)DEVICE_FOUND={q,ids:[]}}
    render();
  },250);
}
// One box ticked or cleared changes the drafted set, and only that one: the
// rest of the set is not on screen to be read back.
function tickDevice(box){
  const m=FORM_REC;if(!m)return;
  const now=new Set(drafted('memDevices',listedOf(m.id)).split(',').filter(Boolean));
  if(box.checked)now.add(box.value);else now.delete(box.value);
  draft('memDevices',[...now].sort().join(','));
}

// Add makes the member, then gives them what the other tabs drafted, as Save
// does on a member already there.
async function addMember(){
  harvest();
  const m=NEW_MEMBER;if(!m)return;
  const got=k=>DRAFT[k]!==undefined?DRAFT[k]:undefined;
  const role=got('role')??m.role;
  try{
    const made=await api(`/members`,{method:'POST',
      body:{email:got('email')??'',first_name:got('first_name')??'',last_name:got('last_name')??'',role,
        ...(signsInBy('password')?{password:got('password')??m.password}:{})}});
    // The app server starts a Limited member on nothing made later; the boxes
    // say what this one is to have either way.
    DRAFT.new_segments=!!(got('new_segments')??m.newSegments);
    DRAFT.new_policies=!!(got('new_policies')??m.newPolicies);
    await sendMemberDraft(made.user_id,role);
    NEW_MEMBER=null;
    dropDraft();
    invalidate('devices','members');
    DEVICE_FOR='';
    close_();await refresh();
  }catch(e){fail(e)}
}
// A random password: this page's convenience, and nothing the app server knows
// of. Eighteen bytes, written in letters and digits.
function randomPassword(){
  const bytes=crypto.getRandomValues(new Uint8Array(18));
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g,'-').replace(/\//g,'_');
}
function resetTwoFactor(id){
  ask({title:'Reset 2FA?',body:'Set up again at the next sign-in.',ok:'Reset',danger:true,go:async()=>{
    try{
      await api(`/members/${id}/totp`,{method:'DELETE'});
      if(id===ME())await reloadMe();
    }catch(e){fail(e)}
  }});
}
// A box ticked or cleared changes the draft, not the member.
function tickMember(field,name){
  draft(field,[...document.querySelectorAll(`dialog input[name=${name}]:checked`)].map(x=>x.value).sort().join(','));
}
// Every tab's changes at once: the role, then the time frame, then whether
// new Segments and Policies are given, then the sets as the rows to add and
// take away. The time frame only for a role that has one.
// Owner picked as the role is a transfer: asked first, then sent on its own
// after the rest, since the owner becomes an Admin with it.
async function saveMember(id,confirmed){
  // Confirmed, the dialog's fields were read before the question.
  if(!confirmed)harvest();
  const m=MEMBER_ROWS.find(x=>x.id===id)||{};
  const transfer=DRAFT.role==='owner';
  if(transfer&&!confirmed){
    ask({title:'Transfer Ownership?',body:`${m.name||m.email} becomes the Owner. You become an Admin.`,
      ok:'Transfer',danger:true,go:()=>saveMember(id,true)});
    return;
  }
  const role=DRAFT.role!==undefined?DRAFT.role:m.role;
  try{
    if(DRAFT.first_name!==undefined||DRAFT.last_name!==undefined)await api(`/members/${id}`,{method:'PATCH',
      body:{first_name:DRAFT.first_name??m.firstName??'',last_name:DRAFT.last_name??m.lastName??''}});
    if(DRAFT.role!==undefined&&!transfer)await api(`/members/${id}`,{method:'PATCH',body:{role:DRAFT.role}});
    await sendMemberDraft(id,role);
    // Your own Assignable Policies decide the pickers on every page.
    if(id===ME())ME_USER=await readMe();
    if(transfer){
      await api(`/members/${id}`,{method:'PATCH',body:{role:'owner'}});
      ME_USER=await readMe();
    }
    dropDraft();
    invalidate('devices','members');
    DEVICE_FOR='';
    close_();await refresh();
  }catch(e){fail(e)}
}
// What the tabs drafted but the role: the time frame, what made later is
// given too, and the Segments and Devices given, each one added or taken
// away against what the member had.
async function sendMemberDraft(id,role){
  const sets=[['segments','segment_id',SEGMENT_MEMBERSHIPS],
    ['devices','device_id',null],['policies','policy_id',POLICY_MEMBERSHIPS]];
  const later={};
  for(const k of ['new_segments','new_policies'])if(DRAFT[k]!==undefined)later[k]=DRAFT[k];
  // Typed in this browser's zone, sent in UTC; a field cleared is no bound.
  const frame={};
  if(FRAMED_ROLES.includes(role))for(const k of ['active_from','active_until'])
    if(DRAFT[k]!==undefined)frame[k]=fromLocal(DRAFT[k]);
  if(Object.keys(frame).length)await api(`/members/${id}`,{method:'PATCH',body:frame});
  if(Object.keys(later).length)await api(`/members/${id}`,{method:'PATCH',body:later});
  for(const [field,key,rows] of sets){
    if(DRAFT[field]===undefined)continue;
    const want=new Set(DRAFT[field].split(',').filter(Boolean));
    const had=new Set((rows?memberSet(rows,key,id):listedOf(id)).split(',').filter(Boolean));
    for(const x of want)if(!had.has(x))
      await api(`/members/${id}/${field}/${x}`,{method:'POST'});
    for(const x of had)if(!want.has(x))
      await api(`/members/${id}/${field}/${x}`,{method:'DELETE'});
  }
}
function setDisabled(id,off){
  doDisabled(id,off);
}
async function doDisabled(id,off){
  await mutate(`/members/${id}`,{method:'PATCH',body:{disabled:off}});
}

// Only a disabled member is deleted, and deleting cannot be undone.
function removeMember(id){
  const m=MEMBER_ROWS.find(x=>x.id===id)||{};
  ask({title:'Delete Member?',body:m.name||m.email||'',ok:'Delete',danger:true,
    go:()=>mutate(`/members/${id}`,{method:'DELETE'})});
}

// Team's Settings tab. Sign-in is a panel per way in, any of them on at once:
// Password, with the 2FA everybody signing in with one gets past; Single
// Sign-On and its provider, which handles 2FA itself; and Identity-Aware
// Proxy, the proxy in front of the app server and how its token is checked.
// The way this Session came in stays on. A way's fields show only while it is
// ticked, and are kept while it is off. SMTP, the server Email Code goes
// through, sits in the Password panel and shows only while the password is on
// and Enforce 2FA is Email Code, the one thing it is for. An admin reads all of it and sends a test message; only the owner
// changes it. Neither secret is read back: blank keeps it.
const TWO_FACTORS=[['off','Off'],['totp','Authenticator App'],['email','Email Code']];
// What each proxy puts its token in and signs it as. Provider is the page's
// shortcut, never stored: choosing one fills these in.
const IAP_PROVIDERS=[['cloudflare','Cloudflare Access'],['google','Google IAP'],['custom','Custom']];
const IAP_DEFAULTS={
  cloudflare:{header:'Cf-Access-Jwt-Assertion',keys:'https://<team>.cloudflareaccess.com/cdn-cgi/access/certs',
    issuer:'https://<team>.cloudflareaccess.com'},
  google:{header:'x-goog-iap-jwt-assertion',keys:'https://www.gstatic.com/iap/verify/public_key-jwk',
    issuer:'https://cloud.google.com/iap'}};
// The provider the saved values are, or Custom.
function iapProviderOf(st){
  const header=st.iapHeader.toLowerCase();
  const team=/^https:\/\/([^/]+)\.cloudflareaccess\.com$/.exec(st.iapIssuer);
  if(team&&header==='cf-access-jwt-assertion'&&st.iapKeys===st.iapIssuer+'/cdn-cgi/access/certs')return 'cloudflare';
  const g=IAP_DEFAULTS.google;
  if(header===g.header&&st.iapKeys===g.keys&&st.iapIssuer===g.issuer)return 'google';
  return 'custom';
}
function iapProviderChosen(){
  const d=IAP_DEFAULTS[val('setIapProvider')];
  if(!d)return;
  for(const [id,v] of [['setIapHeader',d.header],['setIapKeys',d.keys],['setIapIssuer',d.issuer]])
    document.getElementById(id).value=v;
}
function mailShown(){
  const on=document.getElementById('setPasswordOn').checked&&val('setTwoFactor')==='email';
  for(const r of document.querySelectorAll('[data-mail]'))r.hidden=!on;
}
// A way in's Enabled box: the way this Session came in is ticked and cannot be
// unticked from it, which the disabled box shows on its own.
const wayEnabled=(id,way,on,off,change='')=>{
  const mine=ME_USER.via===way;
  return `<div class="r"><label class="check"><input type="checkbox" id="${id}" ${on||mine?'checked':''}
    ${off||mine?'disabled':''} onchange="wayShown('${way}',this.checked)${change?';'+change:''}"><span>Enabled</span></label></div>`;
};
// A way's own rows, under its Enabled box: shown only while it is ticked.
const wayRows=(way,on,...rows)=>rows.map(r=>r.replace(/^<(\w+)/,`<$1 data-way="${way}"${on||ME_USER.via===way?'':' hidden'}`));
function wayShown(way,on){
  for(const r of document.querySelectorAll(`[data-way="${way}"]`))r.hidden=!on;
}
S.signin=()=>{
  const st=SETTINGS,mine=can.owner(),off=mine?'':'disabled';
  return settingsPage('signin',mine,
    namedPanel('Password',
      wayEnabled('setPasswordOn','password',st.passwordOn,!mine,'mailShown()'),
      ...wayRows('password',st.passwordOn,
        pickRow('Enforce 2FA',`<select id="setTwoFactor" onchange="mailShown()" ${off}>${pickOptions(TWO_FACTORS,st.twoFactor,PAIRS)}</select>`)),
      // The server Email Code goes through, under the 2FA that needs it.
      ...[pickRow('SMTP Host',`<input id="setMailHost" value="${esc(st.mailHost)}" ${off}>`),
        pickRow('SMTP Port',numberField('setMailPort',st.mailPort,1,65535,!mine)),
        pickRow('SMTP User',`<input id="setMailUser" value="${esc(st.mailUser)}" autocomplete="off" ${off}>`),
        pickRow('SMTP Password',`<input id="setMailPassword" type="password" autocomplete="new-password"
          placeholder="${st.mailPasswordSet?'Set':''}" ${off}>`),
        pickRow('From',`<input id="setMailFrom" type="email" value="${esc(st.mailFrom)}" ${off}>`),
        `<div class="r"><span class="row right">${btn('Send Test','','sendMailTest()')}</span></div>`]
        .map(r=>r.replace(/^<(\w+)/,`<$1 data-mail${st.passwordOn&&st.twoFactor==='email'?'':' hidden'}`)))+
    namedPanel('Single Sign-On',
      wayEnabled('setSsoOn','sso',st.ssoOn,!mine),
      ...wayRows('sso',st.ssoOn,
      pickRow('Issuer',`<input id="setSsoIssuer" value="${esc(st.ssoIssuer)}" placeholder="https://" ${off}>`),
      pickRow('Client ID',`<input id="setSsoClient" value="${esc(st.ssoClient)}" ${off}>`),
      pickRow('Client Secret',`<input id="setSsoSecret" type="password" autocomplete="off"
        placeholder="${st.ssoClient?'Unchanged':''}" ${off}>`),
      fact('Redirect URI',`<span class="code mono">${esc(location.origin+'/api/sign-in/sso/callback')}</span>`)))+
    namedPanel('Identity-Aware Proxy',
      wayEnabled('setIapOn','iap',st.iapOn,!mine),
      ...wayRows('iap',st.iapOn,
      pickRow('Provider',`<select id="setIapProvider" onchange="iapProviderChosen()" ${off}>${pickOptions(IAP_PROVIDERS,iapProviderOf(st),PAIRS)}</select>`),
      pickRow('Header',`<input id="setIapHeader" class="mono" value="${esc(st.iapHeader)}" spellcheck="false" ${off}>`),
      pickRow('Keys URL',`<input id="setIapKeys" value="${esc(st.iapKeys)}" placeholder="https://" spellcheck="false" ${off}>`),
      pickRow('Issuer',`<input id="setIapIssuer" value="${esc(st.iapIssuer)}" placeholder="https://" spellcheck="false" ${off}>`),
      pickRow('Audience',`<input id="setIapAudience" class="mono" value="${esc(st.iapAudience)}" spellcheck="false" ${off}>`),
      pickRow('Email Claim',`<input id="setIapEmailClaim" class="mono" value="${esc(st.iapEmailClaim)}" spellcheck="false" ${off}>`))),
    'saveSignIn()');
};
// Through mail as it is saved, to the address signed in.
async function sendMailTest(){
  try{
    await api('/settings/mail/test',{method:'POST'});
    const said=document.getElementById('saved-signin');
    if(said)said.textContent='Sent.';
  }catch(e){fail(e)}
}
// Sign-in last: turning a way off signs out every Session it opened. Mail
// goes before 2FA when 2FA is to be email, which needs its host, and after it
// otherwise, so a host is taken away only once 2FA no longer needs it. With
// the password off, 2FA is left as it is.
function saveSignIn(){
  const on=id=>document.getElementById(id).checked;
  const sign_in={
    password:{enabled:on('setPasswordOn')},
    sso:{enabled:on('setSsoOn'),issuer:val('setSsoIssuer'),client_id:val('setSsoClient'),client_secret:val('setSsoSecret')},
    iap:{enabled:on('setIapOn'),header:val('setIapHeader'),keys_url:val('setIapKeys'),issuer:val('setIapIssuer'),
      audience:val('setIapAudience'),email_claim:val('setIapEmailClaim')}};
  const mail={host:val('setMailHost'),port:Number(val('setMailPort')),user:val('setMailUser'),
    password:document.getElementById('setMailPassword').value,from:val('setMailFrom')};
  const twoFactor=val('setTwoFactor');
  saveSettings('signin',!sign_in.password.enabled?{mail,sign_in}
    :twoFactor==='email'?{mail,two_factor:{method:twoFactor},sign_in}
    :{two_factor:{method:twoFactor},mail,sign_in});
}
