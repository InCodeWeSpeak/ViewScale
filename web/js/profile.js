/* The profile section of the console. */

// A TOTP being added: the secret and its QR code, until a first code saves it.
let TOTP_SETUP=null;


// Your account, opened from your initials: who you are, your password and
// 2FA where you sign in with a password, every Connection you hold, and your
// API keys.
function profileModal(){
  const me=ME_USER||{};
  const named=U(ME());
  // Signed in through single sign-on or a proxy, the provider holds the
  // account: the name is shown, and there is no password or 2FA here.
  const held=WAYS_IN.find(w=>w[0]===me.via&&w[0]!=='password');
  const mine=!held;
  // A name is an Admin's to change, their own included: below Admin it is
  // shown, not offered as a field.
  const naming=can.admin();
  const nameRows=naming?[
      pickRow('First Name',`<input id="myFirstName" value="${esc(me.first_name||'')}">`),
      pickRow('Last Name',`<input id="myLastName" value="${esc(me.last_name||'')}">`)]
    :[fact('Name',esc(personName(me))||'<span class="m">-</span>')];
  const body=[
    panel(
      fact('Email',esc(me.email||named.email||'-')),
      ...nameRows,
      ...(mine?[]:[`<div class="r"><span class="m">Managed by ${esc(held[1])}.</span></div>`]))
    +(mine?namedPanel('Password',
        pickRow('Current Password','<input id="myPassword" type="password" autocomplete="current-password">'),
        pickRow('New Password','<input id="myNewPassword" type="password" autocomplete="new-password">'),
        pickRow('Confirm Password','<input id="myConfirmPassword" type="password" autocomplete="new-password">'))
      +twoFactorCard():''),
    myConnections(),
    myApiKeys()
  ][Math.min(TAB,2)];
  if(TAB===2)loadApiKeys();
  return modal({title:'Profile',close:'closeProfile()',tabs:['Profile','Connections','API Keys'],body,
    save:TAB===0&&mine?'Save':null,onsave:'saveMyName()',
    danger:TAB===0?btn('Sign Out','d','signOut()')+btn('Sign Out Everywhere','d','signOutEveryone()'):''});
}

// Every Connection you hold, newest first, ten a page, Active or Closed; a
// live one can be revoked from its row.
function myConnectionsShown(closed){MY_CLOSED=closed;DIALOG_PAGE=1;render()}
function myConnections(){
  const seg=`<div class="tools"><div class="seg" role="group">${[['Active',false],['Closed',true]].map(([label,closed])=>
    `<button type="button" class="${MY_CLOSED===closed?'on':''}" aria-pressed="${MY_CLOSED===closed}"
       onclick="${call('myConnectionsShown',closed)}">${label}</button>`).join('')}</div></div>`;
  if(!LOADED.has('mine'))return seg+stateLine('reading');
  const list=MY_SESSIONS.filter(s=>liveSession(s)!==MY_CLOSED);
  if(!list.length)return seg+stateLine('empty');
  const {slice,pages}=dialogPaged(list);
  return seg+table(['Kind','Seen From','Last Used','Status',''],slice.map(s=>`<tr>
      <td><div class="row"><i class="dot ${liveSession(s)?'ok':''}"></i>${b(esc(kindOf(s).toUpperCase()))}${youAre(s)}</div></td>
      <td><span class="mono">${esc(s.ip)}</span></td>
      <td>${stamp(s.used)}</td>
      <td>${s.revoked?b('Revoked','bad'):s.expires<NOW()?b('Expired'):b('Active','ok')}</td>
      <td class="right">${liveSession(s)?btn('Revoke','d',call('revokeMine',s.id)):''}</td></tr>`).join(''))
    +dialogPager(pages);
}


// 2FA, where it is an authenticator app: set up or not, and a Reset that sets
// it up again at the next sign-in. Off or an emailed code asks nothing here.
function twoFactorCard(){
  const me=ME_USER||{};
  if(me.two_factor!=='totp')return '';
  const right=control=>`<div class="row"><span class="right">${control}</span></div>`;
  if(TOTP_SETUP)return namedPanel('2FA',`<div class="r"><img class="qr" src="${esc(TOTP_SETUP.qr)}" alt="QR code"></div>`,
    fact('Secret',`<span class="code mono">${esc(TOTP_SETUP.secret)}</span>`),
    // Enter here is this code's, not the dialog's Save.
    pickRow('Authenticator Code',`<input id="totpCode" inputmode="numeric" autocomplete="one-time-code" maxlength="7" placeholder="000000"
      onkeydown="if(event.key==='Enter'){event.preventDefault();confirmTotp()}">`),
    right(btn('Set Up','p','confirmTotp()')));
  // The row's own button says the state: Reset when it is set up, Set Up when
  // it is not, as the member dialog's Sign-in row does.
  return namedPanel('2FA',pickRow('Authenticator App',
    `<span>${me.totp?btn('Reset','','removeTotp()'):btn('Set Up','p','addTotp()')}</span>`));
}

// What the app server says of this account, read again and drawn.
async function reloadMe(){ME_USER=await readMe();render()}

async function addTotp(){
  try{TOTP_SETUP=await api('/members/me/totp',{method:'POST',body:{}});render()}
  catch(e){fail(e)}
}
async function confirmTotp(){
  try{
    await api('/members/me/totp/verify',{method:'POST',body:{code:val('totpCode')}});
    TOTP_SETUP=null;
    await reloadMe();
  }catch(e){fail(e)}
}
function removeTotp(){
  ask({title:'Reset 2FA?',body:'Set up again at the next sign-in.',ok:'Reset',danger:true,go:async()=>{
    try{await api('/members/me/totp',{method:'DELETE'});await reloadMe()}
    catch(e){fail(e)}
  }});
}

// A name is what is shown beside an email, an Admin's to change, their own
// included. A name is optional: blank is no name, and the address stands in.
async function saveMyName(){
  const me=ME_USER||{};
  const renamed=can.admin()&&(val('myFirstName')!==(me.first_name||'')||val('myLastName')!==(me.last_name||''));
  const first_name=renamed?val('myFirstName'):me.first_name||'',last_name=renamed?val('myLastName'):me.last_name||'';
  const password=val('myNewPassword');
  // Typed twice so a typo is not the new password; the server never sees the
  // second copy.
  if(password!==val('myConfirmPassword')){fail(new Error('Passwords do not match.'));return}
  try{
    // One change a call: the name, then the password if one was typed.
    if(renamed)await api('/members/me',{method:'PATCH',body:{first_name,last_name}});
    if(password)await api('/members/me',{method:'PATCH',body:{password,current_password:val('myPassword')}});
    if(ME_USER)Object.assign(ME_USER,{first_name,last_name});
    if(users[ME()])users[ME()].name=personName({first_name,last_name})||users[ME()].email||'';
    invalidate('members');
    closeProfile();
  }catch(e){fail(e)}
}

async function revokeMine(id){
  try{
    await api(`/sessions/${id}`,{method:'DELETE'});
    invalidate('mine','sessions');
    await fetchKeys(['mine']);
    render();
  }catch(e){fail(e)}
}

// Your keys for programs that call the API: your Connections of kind
// api_key. Each acts as you, with your role, until it is revoked. Read when
// the tab is shown.
const API_KEYS={};
const loadApiKeys=()=>lazy(API_KEYS,'all',async()=>
  ({rows:(await readAll('/sessions','sessions',{user_id:'me',kind:'api_key',revoked_at:null,sort:'created_at',dir:'desc'})).sessions}));
function myApiKeys(){
  return lazyView(API_KEYS.all,got=>(got.rows.length
      ?table(['Name','Made','Last Used',''],got.rows.map(k=>`<tr>
          <td>${esc(k.name)}</td>
          <td>${stamp(k.created_at)}</td>
          <td>${k.last_used_at?stamp(k.last_used_at):'<span class="m">Never</span>'}</td>
          <td class="right">${btn('Revoke','d',call('revokeApiKey',k.id))}</td></tr>`).join(''))
      :stateLine('empty'))
    +`<div class="row"><span class="right">${btn('Add','p','addApiKey()')}</span></div>`);
}
function addApiKey(){
  ask({title:'Add API Key',prompt:'Name',ok:'Add',go:async name=>{
    try{
      const made=await api('/sessions',{method:'POST',body:{kind:'api_key',name}});
      delete API_KEYS.all;
      ask({title:'API Key',body:'Shown once. Send it as Authorization: Bearer <key>.',shown:made.key});
    }catch(e){fail(e)}
  }});
}
function revokeApiKey(id){
  ask({title:'Revoke This API Key?',body:'Anything using it stops working.',ok:'Revoke',danger:true,go:async()=>{
    try{await api(`/sessions/${id}`,{method:'DELETE'});delete API_KEYS.all;invalidate('mine','sessions');render()}
    catch(e){fail(e)}
  }});
}

// This browser.
function signOut(){fetch('/api/sessions/current',{method:'DELETE'}).then(()=>location.reload())}
// Every browser and every agent of yours; API keys are unaffected.
function signOutEveryone(){
  ask({title:'Sign Out Everywhere?',body:'Every browser and every agent. API keys unaffected.',
    ok:'Sign Out Everywhere',danger:true,
    go:()=>fetch('/api/members/me/sessions',{method:'DELETE'}).then(()=>location.reload())});
}
