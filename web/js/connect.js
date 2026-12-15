// The Connect page: one Device, its screen as large as the window allows, and
// the chat, command, files and tools panels beside it -- plus the one
// sealed channel they ride.

// ---- the page ----

// Which Device: it is in the address, /connect/<device>.
// A guest link, /guests/<device>/<invite>/<token>, is this page too: it
// joins the invite with the token, which gives this browser a guest
// Connection, and goes on to the Device, with ?guest=<invite> on the address,
// which is how this page knows it is a guest's. A guest is nobody's member:
// the page reads its Device and its invite at /api/guests/<invite> alone, and
// it shows no link into the console.
const PATH_PARTS=location.pathname.split('/').map(x=>decodeURIComponent(x||''));
const GUEST_LINK=PATH_PARTS[1]==='guests'?{device:PATH_PARTS[2]||'',invite:PATH_PARTS[3]||'',token:PATH_PARTS[4]||''}:null;
const GUEST_TOKEN=GUEST_LINK?GUEST_LINK.token:'';
const GUEST=GUEST_TOKEN?'':new URLSearchParams(location.search).get('guest')||'';
const DEVICE_ID=GUEST_TOKEN?'':PATH_PARTS[2]||'';
// The connection shown, /connect/<device>/<connection>: by default the
// Device's daemon, or its first connection.
let CONNECTION=GUEST_TOKEN?'':PATH_PARTS[3]||'';
let DEVICE,POLICY=null,GROUP=null,BOOTED=false,FAULT='';
// The account signed in, from readMe: chat and People tell its own from
// everybody else's by it. A guest's is their invite, which the Device names
// their lines by.
let ME_USER=null;
const myRole=()=>(ME_USER||{}).role;

// What the panels below ask for, answered for the one Device this page is on.
const N=id=>id===DEVICE_ID?DEVICE:undefined;
const devicePolicy=()=>POLICY||NO_POLICY;
const R=id=>GROUP&&GROUP.id===id?GROUP:null;
// The Segment this Device is in, for the line written on it for people.
let SEGMENT=null;
// The console's own screens are one page away.
const consoleAt=page=>`/${page}`;
// Back to the list this page was opened from, as it was left: its search, sort,
// page and scroll are on that history entry, and a fresh link would lose them.
const LIST_PAGE=/^\/(devices(\/[^/]*)?)?$/;
function backToList(e){
  try{
    const from=new URL(document.referrer);
    if(from.origin===location.origin&&LIST_PAGE.test(from.pathname)&&history.length>1){e.preventDefault();history.back()}
  }catch(err){}
}
// The Policy, as a line on a panel names it: a link to it in the console, or
// for a guest, who has no console, its plain word.
const policyRef=pol=>GUEST?'The Policy':`<a href="${consoleAt('policy/'+pol.id)}" class="link">${esc(pol.name)}</a>`;
const offLink=(pol,why)=>`<div class="empty"><b>Off</b>
  ${policyRef(pol)} ${why}</div>`;

// A guest's calls, all under /api/guests, which never go through api(): a 401
// there sends the page to a sign-in a guest has no way through. The app
// server's words are shown instead.
async function guestApi(path,options={}){
  const r=await fetch('/api/guests'+path,{headers:{'content-type':'application/json'},...options,
    body:options.body?JSON.stringify(options.body):undefined});
  const b=await r.json().catch(()=>({}));
  if(!r.ok)throw Object.assign(new Error(b.error||('HTTP '+r.status)),{status:r.status});
  return b;
}
// What a guest's page is drawn with: the Device, with the person levels of
// its Policy, which are a guest's, and their own invite, which says who they
// are.
async function guestRead(){
  const {device,invite}=await guestApi(`/${encodeURIComponent(GUEST)}`);
  ME_USER={id:invite.id,name:invite.name,guest:true,role:'guest'};
  return {device,policy:device.policy};
}
async function startGuest(){
  if(GUEST_TOKEN){
    // The link's secret, traded once for this browser's guest Connection; the
    // address it was on goes from the history with it.
    try{
      await guestApi(`/${encodeURIComponent(GUEST_LINK.invite)}/join`,{method:'POST',body:{token:GUEST_TOKEN}});
      location.replace(`/connect/${encodeURIComponent(GUEST_LINK.device)}?`+qs({guest:GUEST_LINK.invite}));
      return;
    }catch(e){FAULT=e.message}
  }else{
    try{
      const r=await guestRead();
      DEVICE=onConnection(asDevice(r.device));
      POLICY=r.policy?asPolicy({...r.policy,id:'',name:''}):null;
      setInterval(reread,REREAD_EVERY);NEXT_READ=Date.now()+REREAD_EVERY;
      setInterval(()=>{const el=document.getElementById('retryin');if(el)el.textContent=retryWords()},1000);
    }catch(e){FAULT=e.message}
  }
  BOOTED=true;
  render();
}

async function start(){
  if(GUEST_TOKEN||GUEST)return startGuest();
  if(!DEVICE_ID){location.replace('/');return}
  try{
    // The account and its role.
    ME_USER=await readMe();
    if(!ME_USER.role){location.replace('/');return}
    // The Device with its Policy, Group and Segment beside it.
    const one=await api(`/devices?`+qs({id:DEVICE_ID,resolve:true}));
    const row=(one.devices||[])[0];
    DEVICE=row?onConnection(asDevice(row)):null;
    if(DEVICE){
      POLICY=row.policy?asPolicy(row.policy):null;
      GROUP=row.group?{id:row.group.id,name:row.group.name}:null;
      SEGMENT=row.segment?{id:row.segment.id,name:row.segment.name}:null;
      INSTRUCTIONS=(await api('/instructions?'+qs({device_id:DEVICE_ID}))).instructions;
      setInterval(reread,REREAD_EVERY);NEXT_READ=Date.now()+REREAD_EVERY;
      setInterval(()=>{const el=document.getElementById('retryin');if(el)el.textContent=retryWords()},1000);
    }
  }catch(e){FAULT=e.message}
  BOOTED=true;
  render();
}

// The Device's row, read again every 10 s, so a Device that goes or
// comes back while the page is open is shown as it is -- and one that is back
// is watched again without a reload. An offline one counts down to the next
// read.
const REREAD_EVERY=10000;
let NEXT_READ=0;
const retryWords=()=>{
  const s=Math.max(1,Math.ceil((NEXT_READ-Date.now())/1000));
  return `Retrying in ${s} second${s===1?'':'s'}…`;
};
async function reread(){
  NEXT_READ=Date.now()+REREAD_EVERY;
  // An open channel already says the Device is online, and a hidden tab shows
  // nothing; a guest still reads, to learn when the invite ends.
  if(document.hidden||(!GUEST&&linkOpen()))return;
  try{
    const r=GUEST?{devices:[(await guestRead()).device]}:await api(`/devices?id=${encodeURIComponent(DEVICE_ID)}`);
    const row=(r.devices||[])[0];
    if(!row||!DEVICE)return;
    const was=DEVICE.status;
    DEVICE=onConnection(asDevice(row));
    if(was===DEVICE.status)return;
    const back=DEVICE.status==='online';
    // Back: the channel that could not open because it was offline opens again.
    if(back&&LINK_STATE==='offline')LINK_STATE='';
  }catch(e){
    // A guest whose invite ended, or whose Connection is gone, has nothing
    // left here: the page says so and stops.
    if(GUEST&&(e.status===401||e.status===410))return linkEnded(e.message);
  }
  render();
}

// Everything written for a person about this Device, in the order it applies:
// the settings, then the Segment it is in, the Policy that governs it, the Group
// it is labelled with and the Device itself -- those four in one dialog. The
// Segment is asked here as well as on the Devices page, since a link can open
// this page without passing that one.
function ackForConnect(n){
  if(!n)return false;
  const pol=devicePolicy(n);
  const grp=R(n.group);
  return ackAsk([
    SEGMENT?ackDue('segment',SEGMENT.id,SEGMENT.name,instructionsOn(SEGMENT.id).person_instruction):null,
    ackDue('policy',pol.id,pol.name,instructionsOn(pol.id).person_instruction),
    grp?ackDue('group',grp.id,grp.name,instructionsOn(grp.id).person_instruction):null,
    ackDue('device',n.id,n.name,instructionsOn(n.id).person_instruction),
  ]);
}
// The instruction that was declined, if one was: nothing it guards is shown.
function declined(n){
  const pol=devicePolicy(n);
  const grp=R(n.group);
  if(ackRefused('settings',SETTINGS_ROW))return ['settings',SETTINGS_ROW,'ViewScale'];
  if(SEGMENT&&ackRefused('segment',SEGMENT.id))return ['segment',SEGMENT.id,SEGMENT.name];
  if(ackRefused('policy',pol.id))return ['policy',pol.id,pol.name];
  if(grp&&ackRefused('group',grp.id))return ['group',grp.id,grp.name];
  if(ackRefused('device',n.id))return ['device',n.id,n.name];
  return null;
}

// ---- the connections ----

// The Device as the page shows it: as the connection shown, which is what the
// channel opens on. A Web, SSH or RDP connection is a Jump Device's page,
// login or desktop; the daemon is the Device's own Screen and Shell. Whether
// it is online is that connection's.
function onConnection(n){
  const c=n.connections.find(x=>x.id===CONNECTION)||n.daemon||n.connections[0]||null;
  if(!c)return n;
  const jump=c.protocol!=='daemon';
  return {...n,connection:c,status:c.status,since:c.since,protocol:jump?c.protocol:'',
    address:jump?c.address:'',port:jump?c.port:'',jumpServer:jump?c.jumpServer:''};
}

// Another connection of the Device: the channel on this one closes, and one
// opens on the next, as a page opened on it would.
function connectTo(id){
  if(!DEVICE||(DEVICE.connection&&DEVICE.connection.id===id))return;
  CONNECTION=id;
  showConnection(DEVICE);
}
// The Device n shown on the connection picked; when that is not the one
// shown, the page moves to it.
function showConnection(n){
  const before=DEVICE&&DEVICE.connection?DEVICE.connection.id:'';
  DEVICE=onConnection(n);
  const now=DEVICE.connection?DEVICE.connection.id:'';
  if(now===before)return render();
  history.replaceState(null,'',`/connect/${encodeURIComponent(DEVICE_ID)}/${encodeURIComponent(now)}${location.search}`);
  const link=LINK;
  if(link){LINK=null;linkClose(link)}
  clearTimeout(LINK_RETRY);LINK_RETRY=null;
  screenOff(false);SCREEN_PAUSED=false;SCREEN_STOP='';
  sessionReset();
  RDP.form=false;RDP.ask=false;RDP.go=false;
  PEOPLE=[];LINK_STATE='';
  if(['tools','screens','files','elevate','chat'].includes(CONNECT_OVERLAY))CONNECT_OVERLAY='';
  render();
}

// A connection is added where the Device can be reached through a Jump
// Server: a Jump Device, or a Device whose own Policy lets it be one. A Power
// User's and up, as adding a Jump Device is.
const mayEditConnections=()=>!GUEST&&!!DEVICE&&!DEVICE.sharedBy&&roleAt('power');
const mayAddConnection=()=>mayEditConnections()&&(!DEVICE.daemon||DEVICE.jumpServerOn);

// The connections at the foot of the rail, each one button: its mark, its
// name and whether it answers. Pressing one shows it; double-clicking, or a
// long press on a phone, opens its dialog.
let CONN_PRESS=null;
function connPressStart(id){clearTimeout(CONN_PRESS);CONN_PRESS=setTimeout(()=>{CONN_PRESS='held';connEdit(id)},600)}
function connPressEnd(id){
  const held=CONN_PRESS==='held';
  clearTimeout(CONN_PRESS);CONN_PRESS=null;
  if(!held)connectTo(id);
}
function connButtons(n){
  if(!n.connections.length)return '';
  const one=c=>`<button type="button" class="railbtn conn${n.connection&&n.connection.id===c.id?' on':''}"
    aria-pressed="${n.connection&&n.connection.id===c.id}" title="${esc(c.protocol==='daemon'?c.name:`${c.name} · ${connWhere(c)}`)}"
    onpointerdown="${call('connPressStart',c.id)}" onpointerup="${call('connPressEnd',c.id)}" onpointerleave="clearTimeout(CONN_PRESS);CONN_PRESS=null"
    ondblclick="${mayEditConnections()?call('connEdit',c.id):''}" oncontextmenu="event.preventDefault()">
    <i class="dot ${c.status==='online'?'ok':''}"></i>${connIcon(n,c)}<span>${esc(c.name)}</span></button>`;
  return `<div class="railconns">${n.connections.map(one).join('')}${mayAddConnection()?`<button type="button" class="railbtn connadd extra"
    aria-label="Add Connection" title="Add Connection" onclick="connAdd()">${I.plus}</button>`:''}</div>`;
}

// The Add Connection dialog, and a connection's own: Name, the protocol with
// its port beside it, IP or Hostname, a page's Path, and last the Jump Server. A daemon's
// has its name alone: the rest is what it says about itself. The Jump Server
// starts as the one the Device already uses, or the Device itself where it is
// one, and is searched for as on Add Jump Device: there can be hundreds.
let CONN_EDIT=null,CONN_FOUND=null,CONN_TYPING=null;
function connOpen(a){
  CONN_EDIT=a;CONN_FOUND=null;
  if(!a.daemon&&a.jumpServer){
    if(a.jumpServer===DEVICE.id)a.jumpServerQ=DEVICE.name;
    else api('/devices?'+qs({id:a.jumpServer})).then(r=>{
      const row=(r.devices||[])[0];
      if(row&&CONN_EDIT===a&&a.jumpServerQ===''){a.jumpServerQ=row.name;render()}
    },()=>{});
  }
  render();
}
function connAdd(){
  const n=DEVICE;
  const jumpServer=n.daemon?n.id:(n.connections.find(c=>c.jumpServer)||{}).jumpServer||'';
  connOpen({id:'',name:'',jumpServer,jumpServerQ:'',address:'',protocol:'https',port:'',path:'',daemon:false});
}
function connEdit(id){
  if(!mayEditConnections())return;
  const c=DEVICE.connections.find(x=>x.id===id);
  if(!c)return;
  connOpen({id:c.id,name:c.name,jumpServer:c.jumpServer,jumpServerQ:'',address:c.address,protocol:c.protocol==='daemon'?'':c.protocol,
    port:String(c.port||''),path:c.path||'',daemon:c.protocol==='daemon'});
}
// Typing lets go of the Jump Server chosen; the Devices found are those whose
// Policy lets them carry a connection, by name.
function connServerSearch(value){
  const a=CONN_EDIT;if(!a)return;
  a.jumpServerQ=value;a.jumpServer='';
  clearTimeout(CONN_TYPING);
  const q=value.trim();
  if(!q){CONN_FOUND=null;render();return}
  CONN_TYPING=setTimeout(async()=>{
    let rows=[];
    try{rows=(await api('/devices?'+qs({q,jump_server:true,sort:'name',limit:20}))).devices}catch(e){}
    if(CONN_EDIT===a&&a.jumpServerQ.trim()===q)CONN_FOUND={q,rows:rows.map(n=>({id:n.id,name:n.name}))};
    render();
  },250);
}
function connServerChosen(id){
  const a=CONN_EDIT;if(!a||!CONN_FOUND)return;
  const n=CONN_FOUND.rows.find(x=>x.id===id);if(!n)return;
  a.jumpServer=n.id;a.jumpServerQ=n.name;CONN_FOUND=null;
  render();
}
const connSet=(key,value)=>{if(CONN_EDIT)CONN_EDIT[key]=value};
function connClose(){CONN_EDIT=null;CONN_FOUND=null;render()}
const connsPath=()=>`/devices/${encodeURIComponent(DEVICE_ID)}/connections`;
async function connSave(){
  const a=CONN_EDIT;
  if(!a)return;
  const body=a.daemon?{name:a.name}:{name:a.name||undefined,jump_server_id:a.jumpServer,address:a.address,protocol:a.protocol,port:Number(a.port)||undefined,
    ...(onPage(a.protocol)?{path:a.path}:{})};
  try{
    const r=await api(a.id?`${connsPath()}/${encodeURIComponent(a.id)}`:connsPath(),{method:a.id?'PATCH':'POST',body});
    CONN_EDIT=null;
    if(r&&r.id)CONNECTION=r.id;
    await connReread();
  }catch(e){fail(e)}
}
async function connDelete(){
  const a=CONN_EDIT;
  if(!a||!a.id)return;
  const last=DEVICE.connections.length===1;
  try{await api(`${connsPath()}/${encodeURIComponent(a.id)}`,{method:'DELETE'})}
  catch(e){return fail(e)}
  CONN_EDIT=null;
  if(last){location.href=consoleAt('devices');return}
  if(CONNECTION===a.id)CONNECTION='';
  await connReread();
}
// The Device read again after its connections changed, and shown on the
// connection that is now picked.
async function connReread(){
  try{
    const row=((await api(`/devices?`+qs({id:DEVICE_ID}))).devices||[])[0];
    if(row)return showConnection(asDevice(row));
  }catch(e){fail(e)}
  render();
}
function connModal(a){
  const typed=(key,attrs='')=>`<input id="conn_${key}" value="${esc(a[key])}" oninput="connSet('${key}',this.value)" ${attrs}>`;
  // What the search found, until one is chosen, laid over what follows.
  const q=(a.jumpServerQ||'').trim(),found=q&&!a.jumpServer&&CONN_FOUND&&CONN_FOUND.q===q?CONN_FOUND.rows:null;
  const choices=found?`<div class="suggest" role="listbox">${found.map(n=>`<button type="button" role="option"
      onmousedown="event.preventDefault()" onclick="connServerChosen(${literal(n.id)})">${esc(n.name)}</button>`).join('')
      ||'<span class="m">None found.</span>'}</div>`:'';
  const body=a.daemon?panel(pickRow('Name',typed('name','required'))):panel(
    pickRow('Name',typed('name',`placeholder="${esc(PROTOCOL_NAME[a.protocol]||'')}"`)),
    pickRow('Protocol',`<span class="row protoport"><select id="conn_protocol" onchange="connSet('protocol',this.value);render()">${pickOptions(Object.entries(PROTOCOL_NAME),a.protocol,PAIRS)}</select>${
      typed('port',`class="port" type="number" min="1" max="65535" aria-label="Port" title="Port" placeholder="${PROTOCOL_PORT[a.protocol]}"`)}</span>`),
    pickRow('IP or Hostname',typed('address','required spellcheck="false"')),
    ...(onPage(a.protocol)?[pickRow('Path',typed('path','spellcheck="false" placeholder="/"'))]:[]),
    pickRow('Jump Server',`<span class="suggestbox"><input id="conn_jumpServerQuery" autocomplete="off" spellcheck="false" placeholder="Search…"
      value="${esc(a.jumpServerQ)}" oninput="connServerSearch(this.value)">${choices}</span>`));
  return `<dialog class="ask" oncancel="event.preventDefault();connClose()">
    <form onsubmit="event.preventDefault();hold(this.querySelector('[type=submit]'),()=>connSave())">
    <div class="mhead"><h2>${a.id?esc(a.name||'Connection'):'Add Connection'}</h2>${closeX('connClose()')}</div>
    <div class="mbody">${body}</div>
    <div class="mfoot">${a.id&&!a.daemon?btn('Delete','d','connDelete()'):''}<div class="right">${btn('Cancel','','connClose()')}
      <button class="btn p" type="submit">${a.id?'Save':'Add'}</button></div></div>
  </form></dialog>`;
}

// ---- the panels ----

// One panel beside the screen at a time, opened from the rail and closed by
// pressing its button again.
let CONNECT_OVERLAY='';
function connectPanel(which){
  CONNECT_OVERLAY=which===CONNECT_OVERLAY?'':which;
  if(CONNECT_OVERLAY==='chat')CHAT_UNREAD=0;
  // The folder is read again each time the panel opens, where it was left.
  if(CONNECT_OVERLAY==='files')filesGo(filesHome());
  metricsWatch();
  render();
}

// What the screen's place shows: the Screen, or the Shell everybody on this
// Device shares. A Jump Device has the one it is: a page or a remote desktop
// is a Screen, watched and driven as a desktop is, and an SSH login a Shell.
let MODE='screen';
// A Jump Device shown on the Screen: a Web page or an RDP desktop.
const shownOnScreen=n=>onPage(n.protocol)||n.protocol==='rdp';
// A Device with no desktop is on the Shell whatever was last pressed.
const modeOf=n=>n&&n.protocol?(shownOnScreen(n)?'screen':'terminal'):n&&!n.desktop?'terminal':MODE;
const sessionShown=n=>!!n&&modeOf(n)==='terminal';
// A Web Jump Device's page or an RDP Jump Device's desktop: a Screen with no
// software behind it, the size of the space it is shown in.
const pageShown=()=>Boolean(DEVICE)&&shownOnScreen(DEVICE);
// An RDP desktop's sign-in (rdpBuild): the kept form, whether it is shown,
// whether it waits on the person, and whether the next start carries it. The
// form stays up until a sign-in starts the desktop; a failure is a toast.
const RDP={host:null,form:false,ask:false,go:false,sent:null,retry:null};
function setMode(m){
  if(m===MODE||(DEVICE&&DEVICE.protocol))return;
  MODE=m;
  // The screen is let go while the Shell is shown, and asked for again after.
  if(m==='terminal')screenOff(false);
  render();
}

function screenToggle(){
  // Connecting counts as on, so a press while the screen is on its way pauses
  // rather than asking for it twice.
  SCREEN_TRIES=0;
  if(['live','connecting'].includes(screenState())){SCREEN_PAUSED=true;screenOff(true)}
  else{
    SCREEN_PAUSED=false;SCREEN_STOP='';
    // Play is also how a channel refused for its keys, or not let in, is
    // asked for again.
    if(['refused','declined'].includes(LINK_STATE))LINK_STATE='';
  }
  render();
}

const PANELS={
  chat:'Chat',files:'Files',people:'People',tools:'Tools',elevate:'Elevate',
  screens:'Screens',details:'Details',more:'More',
};
// Details has a second tab, Metrics: what the connection does, beside what
// the Device is.
let DETAILS_TAB='details';
function setDetailsTab(t){DETAILS_TAB=t;metricsWatch();render()}
const metricsShown=()=>CONNECT_OVERLAY==='details'&&DETAILS_TAB==='metrics';

// Screen and Shell, whichever this Device or Jump Device has: a Jump Device
// has the one its protocol is, an installed Device what its Policy lets
// people see, and no Screen where it has no desktop.
const modesOf=(n,pol)=>n.protocol
  ?[shownOnScreen(n)?['screen','screen','Screen']:['terminal','command','Shell']]
  :[pol.view!=='off'&&n.desktop?['screen','screen','Screen']:null,pol.commands!=='off'?['terminal','command','Shell']:null].filter(Boolean);

// The rail's buttons. On a phone it is the same four on every connection,
// Chat, Files, Tools and More, so switching changes only the picture: one
// that does not apply is greyed in place (phoneOnly), and the connections are
// in More.
function rail(n,pol){
  const item=(key,icon,count,extra)=>`<button type="button" class="railbtn${
    CONNECT_OVERLAY===key?' on':''}${extra?' extra':''}" aria-pressed="${CONNECT_OVERLAY===key}"
    onclick="${call('connectPanel',key)}">${I[icon]}<span>${PANELS[key]}</span>${
    count?`<span class="count">${count}</span>`:''}</button>`;
  const greyed=(key,icon)=>`<button type="button" class="railbtn phone na" disabled>${I[icon]}<span>${PANELS[key]}</span></button>`;
  const more=`<button type="button" class="railbtn more${['elevate','screens','more'].includes(CONNECT_OVERLAY)?' on':''}"
      onclick="connectPanel('more')">${I.more}<span>More</span></button>`;
  // A Jump Device has no software on it: nothing to talk in, move files with
  // or raise. A page or a remote desktop has the Screen's Tools and pop-out.
  // Who is on it is the faces in the top bar, and Details the i beside them.
  if(n.protocol)return `<nav class="accrail" aria-label="Panels">${greyed('chat','chat')}${greyed('files','folder')}
    ${shownOnScreen(n)?item('tools','keys'):greyed('tools','keys')}
    ${shownOnScreen(n)&&pipShown()?pipButton('railbtn extra'):''}<span class="railgap"></span>${more}${connButtons(n)}</nav>`;
  return `<nav class="accrail" aria-label="Panels">
    ${item('chat','chat',CHAT_UNREAD)}
    ${pol.files!=='off'?item('files','folder'):greyed('files','folder')}
    ${sessionShown(n)?greyed('tools','keys'):item('tools','keys')}
    ${SCREENS.length>1?item('screens','screen',0,true):''}
    ${pipShown()?pipButton('railbtn extra'):''}
    <span class="railgap"></span>
    ${elevateShown(n)?item('elevate','shield',0,true):''}
    ${installable(n)?installButton('railbtn extra'):''}
    ${endable(n)?endButton('railbtn extra'):''}
    ${more}
    ${connButtons(n)}
  </nav>`;
}

// On a phone, More: the connections first, each with its dot and where it
// answers, the one shown marked; a tap switches, a long press edits, and Add
// Connection ends the list. Then what the Device has beside them. No Pop Out:
// a floating copy on a phone is watch-only.
function moreBody(){
  const n=DEVICE;
  const row=(key,icon)=>`<button type="button" class="btn morebtn" onclick="${call('connectPanel',key)}">${I[icon]}${PANELS[key]}</button>`;
  const conn=c=>`<button type="button" class="btn morebtn moreconn${n.connection&&n.connection.id===c.id?' on':''}"
    aria-pressed="${n.connection&&n.connection.id===c.id}"
    onpointerdown="${call('connPressStart',c.id)}" onpointerup="${call('connPressEnd',c.id)};connectPanel(null)" onpointerleave="clearTimeout(CONN_PRESS);CONN_PRESS=null"
    oncontextmenu="event.preventDefault()"><i class="dot ${c.status==='online'?'ok':''}"></i>${connIcon(n,c)}<span>${esc(c.name)}</span><small class="m">${
    esc(c.protocol==='daemon'?OS_NAME[n.os]||n.os||'':`${c.address}:${c.port}`)}</small></button>`;
  const device=`${elevateShown(n)?row('elevate','shield'):''}${SCREENS.length>1?row('screens','screen'):''}${
    installable(n)?installButton('btn morebtn'):''}${endable(n)?endButton('btn morebtn'):''}`;
  return `<h3>Connections</h3>${n.connections.map(conn).join('')}${
    mayAddConnection()?`<button type="button" class="btn morebtn" onclick="connAdd()">${I.plus}Add Connection</button>`:''}${
    device?`<h3>Device</h3>${device}`:''}`;
}

// Pop out: the screen in a window of its own that stays on top of other apps.
// Where the browser has Document Picture-in-Picture (Chrome, Edge) the canvas
// itself moves there, so the screen is driven from it as from the page; where
// it has only a video's (Safari), a copy of the canvas plays there, to watch.
// While it is out the page counts as in view, so the pictures and the
// heartbeat go on with the tab hidden behind other windows.
let PIP=null;
const PIP_WINDOW='documentPictureInPicture' in window;
const PIP_VIDEO=!PIP_WINDOW&&document.pictureInPictureEnabled===true;
const pipShown=()=>SCREEN_ON&&document.pictureInPictureEnabled===true&&(PIP_WINDOW||PIP_VIDEO);
const inView=()=>!document.hidden||!!PIP||!!document.pictureInPictureElement;
const pipButton=cls=>`<button type="button" class="${cls}${PIP||document.pictureInPictureElement?' on':''}" onclick="pipToggle()">${I.pip}<span>Pop Out</span></button>`;
async function pipToggle(){
  if(PIP){PIP.close();return}
  if(document.pictureInPictureElement){document.exitPictureInPicture().catch(()=>{});return}
  const c=SCREEN_CANVAS;
  if(!c)return;
  try{
    if(PIP_WINDOW){
      const w=await documentPictureInPicture.requestWindow({width:Math.round(c.width/2)||640,height:Math.round(c.height/2)||360});
      w.document.head.innerHTML='<style>html,body{margin:0;height:100%;background:#000;overflow:hidden}'
        +'canvas{display:block;width:100%;height:100%;object-fit:contain}</style>';
      for(const [type,f,o] of [['mousemove',onScreenMove],['mousedown',onScreenButton],['mouseup',onScreenButton],
        ['wheel',onScreenWheel,{passive:false}],['contextmenu',onScreenMenu],['keydown',onScreenKey,true],['keyup',onScreenKey,true],
        ['pointerdown',e=>{KEYS_ON_SCREEN=e.target===SCREEN_CANVAS},true]])w.addEventListener(type,f,o);
      w.document.body.append(c);
      PIP=w;
      w.addEventListener('pagehide',()=>{PIP=null;render()});
    }else{
      const v=document.createElement('video');
      v.muted=true;v.srcObject=c.captureStream();
      v.addEventListener('leavepictureinpicture',()=>{v.srcObject=null;render()});
      await v.play();
      await v.requestPictureInPicture();
    }
  }catch(err){}
  render();
}

// A temporary session can be ended from the rail as well as from Details:
// one button above Details, asked about first, since it sits among buttons
// that only open panels. An installed Device is removed from Details alone.
// A Limited member changes no Device's record, so ends and removes nothing.
// Nor does a guest, nor anybody on a Device only because it was shared with
// them: an invite is onto the computer, not into its record.
const mayDelete=()=>!GUEST&&myRole()!=='limited'&&!(DEVICE&&DEVICE.sharedBy);
const endable=n=>!!n&&!n.installed&&!n.protocol&&mayDelete();
const endButton=cls=>`<button type="button" class="${cls}" onclick="removeHere()">${I.x}<span>End</span></button>`;

// ---- Install ----

// Install makes a session an install on the computer it runs on: the same
// Device, handed to the computer's own service. ViewScale asks nothing there;
// on Windows the computer asks for an administrator, and that is the only
// question. An Operator's and up -- never a Limited member's, and never a
// guest's, who has no role here -- and only while the session is online, since
// the computer is asked there and then. Where it goes is chosen here and
// applied once the service says it is installed, so one declined moves nothing.
const ROLE_RANK={limited:0,operator:1,power:2,admin:3,owner:4};
const roleAt=role=>(ROLE_RANK[myRole()]??-1)>=ROLE_RANK[role];
const installable=n=>!GUEST&&!!n&&n.session&&!n.sharedBy&&n.status==='online'&&roleAt('operator');
const installButton=cls=>`<button type="button" class="${cls}" onclick="installAsk()">${I.downloads}<span>Install</span></button>`;
// The dialog: Personal, the installer's own in no Segment, else the Segment it
// goes into; and the Policy it takes; the Segments and Policies to choose from
// once read, whether Personal is offered, and whether the computer is being
// asked. Personal or not is said here and never changed after.
let INSTALL=null;
async function installAsk(){
  INSTALL={name:DEVICE.name||'',segment:'',policy:'',personalOn:false,segments:null,policies:null,busy:false};
  render();
  try{
    // The Segments this member is let into, as moving a Device asks; the
    // Policies they may name: their Assignable Policies, as on a code.
    const [segs,pols]=await Promise.all([readAll(`/segments`,'segments'),readAll(`/policies`,'policies')]);
    if(!INSTALL)return;
    INSTALL.segments=segs.segments.map(g=>({id:g.id,name:g.name}));
    INSTALL.personal=!!(ME_USER&&ME_USER.personal_devices);
    INSTALL.policies=pols.policies.filter(p=>allowedPolicy(p.id)).map(p=>({id:p.id,name:p.name}));
    // It starts where the session is: the Segment and the Policy its code
    // named.
    INSTALL.segment=(INSTALL.segments.find(g=>g.id===DEVICE.segment)||INSTALL.segments[0]||{}).id||'';
    INSTALL.policy=DEVICE.policy||'';
  }catch(e){INSTALL=null;fail(e)}
  render();
}
function installSet(key,value){
  if(!INSTALL)return;
  INSTALL[key]=value;
  render();
}
// Typed into as it is, with no render, so the field keeps its caret. Not
// named installName: the field has that id, and inside the form a handler's
// installName is the field, not this function.
function installTyped(value){if(INSTALL)INSTALL.name=value}
function installClose(){INSTALL=null;render()}
// Done, the dialog closes: the page itself says the Device is installed. A
// failure is the Error dialog, over this one.
async function installGo(){
  const a=INSTALL;
  if(!a||a.busy||!a.segments)return;
  a.busy=true;render();
  try{
    await api(`/devices/${encodeURIComponent(DEVICE_ID)}/install`,{method:'POST',
      body:{...(a.personalOn?{personal:true}:{segment_id:a.segment}),policy_id:a.policy||undefined,name:a.name.trim()||undefined}});
    INSTALL=null;
    reread();
  }catch(e){fail(e)}
  finally{a.busy=false;render()}
}
function installModal(a){
  const ready=!!a.segments;
  // The session's own Policy stays a choice, given or not: keeping it
  // changes nothing. Moving off it needs it among the Assignable Policies, so
  // on one that is not, there is no choice to show.
  const own=DEVICE.policy||'';
  const policies=a.policies&&a.policies.length&&(!own||allowedPolicy(own))?[...new Map([[own,{id:own,name:DEVICE.policyName}],...a.policies.map(p=>[p.id,p])]).values()].filter(p=>p.id):[];
  return `<dialog class="ask" oncancel="event.preventDefault();installClose()">
    <form onsubmit="event.preventDefault();installGo()">
    <div class="mhead"><h2>Install</h2>${closeX('installClose()')}</div>
    <div class="mbody">${!ready?'<div class="wait">Loading…</div>':''}
      ${ready?field('Name',`<input id="installName" maxlength="120" value="${esc(a.name)}" oninput="installTyped(this.value)" ${a.busy?'disabled':''}>`):''}
      ${ready&&a.personal?`<label class="check"><input type="checkbox" id="installPersonal" ${a.personalOn?'checked':''} ${a.busy?'disabled':''}
          onchange="installSet('personalOn',this.checked)"><span>Personal</span></label>`:''}
      ${ready&&!a.personalOn?field('Segment',`<select id="installSegment" onchange="installSet('segment',this.value)" ${a.busy?'disabled':''}>${
          pickOptions(a.segments,a.segment)}</select>`):''}
      ${ready&&policies.length?field('Policy',`<select id="installPolicy" onchange="installSet('policy',this.value)" ${a.busy?'disabled':''}>${
          pickOptions(policies,a.policy)}</select>`):''}
      ${a.busy?'<p class="hint">Installing…</p>':''}</div>
    <div class="mfoot"><div class="right">${btn('Cancel','','installClose()')+`<button class="btn p" type="submit" ${ready&&!a.busy?'':'disabled'}>${a.busy?'<span class="spin"></span>':'Install'}</button>`}</div></div>
  </form></dialog>`;
}

// Which way a channel's frames travel: straight between this browser and the
// Device, or through the app server.
const routeOf=link=>linkDirectNow(link)?'P2P':'Server';
// Where they go: the Device's end of the direct pair, or the app server's address.
const routeAt=link=>{const d=linkDirectNow(link);return d?esc(d.addr||''):esc(`${location.hostname}:${location.port||443}`)};
// The Metrics tab says it as it changes.
const routeChanged=()=>{if(metricsShown())render()};
// What the direct path's pair is: read when the page starts sending on it, and
// with each of the Metrics tab's readings while it is open.
async function routeRead(d){
  const was=d.addr;
  try{
    const s=await d.pc.getStats();let pair=null;
    // The transport names its pair in Chrome; Firefox marks it selected;
    // Safari has neither, and the pair in use is the nominated one that
    // succeeded and carries the most.
    s.forEach(r=>{if(r.type==='transport'&&r.selectedCandidatePairId)pair=s.get(r.selectedCandidatePairId)});
    s.forEach(r=>{if(!pair&&r.type==='candidate-pair'&&r.selected)pair=r});
    let busiest=null;
    s.forEach(r=>{if(r.type==='candidate-pair'&&r.nominated&&r.state==='succeeded'&&(r.bytesReceived||0)>=((busiest||{}).bytesReceived||0))busiest=r});
    pair=pair||busiest;
    // The Device's end of the pair: the address this page's frames go to.
    const far=pair&&s.get(pair.remoteCandidateId),at=far&&(far.address||far.ip);
    d.addr=at?`${at}:${far.port}`:'';
  }catch(err){}
  if(d.addr!==was)routeChanged();
}

// The Metrics tab: what this page sees of its channel, counted only while
// it is open, and a round trip timed on channel.ping every 5 s. Closing it
// stops all of that, and nothing is kept.
let METRICS=null;
// Round trips are timed on channel.ping, the Metrics tab's and the
// screen's, each under an id of its own that its channel.pong carries back.
function metricsWatch(){
  const open=metricsShown();
  if(open===Boolean(METRICS))return;
  if(METRICS)clearInterval(METRICS.tick);
  METRICS=open?{at:performance.now(),bytes:0,tick:setInterval(()=>{metricsPing();render()},5000)}:null;
  if(open)metricsPing();
}
function metricsPing(){
  const m=METRICS,now=performance.now(),s=(now-m.at)/1000;
  if(s>1)m.kbs=Math.round(m.bytes/1024/s)+' KB/s';
  m.at=now;m.bytes=0;
  if(linkOpen())linkCall('channel.ping').then(q=>metricsPong(m,now,q));
  const d=LINK&&linkDirectNow(LINK);
  if(d)routeRead(d);
}
// The pong says when the Device read the ping and answered it, by its own
// clock: that much of the round trip was the Device, and the rest the network.
function metricsPong(m,sent,q){
  if(m!==METRICS)return;
  const trip=performance.now()-sent,device=Math.max(0,Number(q.answered)-Number(q.arrived))||0;
  m.rtt=Math.round(trip)+' ms';m.device=Math.round(device)+' ms';m.network=Math.max(0,Math.round(trip-device))+' ms';
  render();
}
function metricsBody(){
  const m=METRICS||{},v=x=>x||'<span class="m">-</span>',c=SCREEN_CANVAS;
  return `<div class="rows">${fact('Route',v(linkOpen()&&routeAt(LINK)))}${fact('Route Method',v(linkOpen()&&routeOf(LINK)))}${fact('Latency',v(m.network))}
    ${fact('Device Load',v(m.device))}${fact('Responsiveness',v(m.rtt))}${fact('Throughput',v(m.kbs))}${fact('Picture Size',v(SCREEN_SEEN&&c&&c.width+' × '+c.height))}${fact('Frame Rate',v(SCREEN_ON&&SCREEN_FPS))}</div>`;
}

// What this Device is.
function detailsBody(n,pol){
  const grp=R(n.group);
  if(n.protocol)return `<div class="rows">
    ${fact('Connection',esc(n.connection.name))}
    ${fact('Status',esc(statusSince(n)))}
    ${fact('IP or Hostname',esc(n.address))}
    ${fact('Protocol',esc(PROTOCOL_NAME[n.protocol]||n.protocol))}
    ${fact('Port',esc(String(n.port)))}
    ${onPage(n.protocol)?fact('Path',esc(n.connection.path||'/')):''}
    ${GUEST?'':fact('Policy',esc(pol.name))}
    ${GUEST?'':fact('Group',grp?esc(grp.name):'<span class="m">-</span>')}
  </div>`;
  return `<div class="rows">
    ${fact('Status',esc(statusSince(n)))}
    ${fact('OS',osi(n))}
    ${fact('Hostname',esc(n.host||'-'))}
    ${fact('Local IPs',n.localIps.length?esc(n.localIps.join(', ')):'<span class="m">-</span>')}
    ${fact('Account',acct(n))}
    ${fact('Mode',mode(n))}
    ${GUEST?'':fact('Policy',esc(pol.name))}
    ${GUEST?'':fact('Group',grp?esc(grp.name):'<span class="m">-</span>')}
    ${GUEST?'':fact('ViewScale Daemon',esc(n.ver))}
  </div>
  ${!mayDelete()?'':`<div class="row">${btn(deletes(n),'d','removeHere()')}</div>`}`;
}

// The Devices dialog's Remove or End, from here: deleted, the Device is told
// so and takes itself off the computer -- a session ends, an install
// uninstalls -- and the page goes back to the Devices.
const removeHere=()=>mayDelete()&&DEVICE&&deleteDevice(DEVICE,{then:()=>{location.href=consoleAt('devices')}});

function panelBody(n,pol){
  switch(CONNECT_OVERLAY){
    case 'chat':return chatBody(n);
    case 'files':return filesBody(n);
    case 'people':return peopleBody();
    case 'tools':return toolsPanel(n,pol);
    case 'elevate':return elevatePanel(n);
    case 'screens':return screensBody(n);
    case 'details':return detailsTabs()+(DETAILS_TAB==='metrics'?metricsBody():detailsBody(n,pol));
    case 'more':return moreBody();
    default:return '';
  }
}

// Details and Metrics, the two tabs of the Details panel.
const detailsTabs=()=>`<div class="tabs">${[['details','Details'],['metrics','Metrics']].map(([t,l])=>
  `<button class="tab${DETAILS_TAB===t?' on':''}" type="button" onclick="setDetailsTab('${t}')">${l}</button>`).join('')}</div>`;

// What a panel has beside its name.
const panelHead=()=>CONNECT_OVERLAY==='files'?filesUpload():'';

// Clear session is a Jump Device's, there while it has a session to clear:
// an SSH login once it shows, an RDP desktop once signed in to, and a page
// whenever its Jump Device is reachable, so a page that will not draw can
// still be cleared. The Device's own Shell has none: it ends with exit.
const clearable=(n,slot,online,wall)=>online&&!wall
  &&(onPage(n.protocol)||(n.protocol==='rdp'&&!RDP.form)||(n.protocol==='ssh'&&slot&&SESSION.on));

// A Web Jump Device's address bar, in the top bar after its name: back,
// forward, and an address to send the page to. It shows where the page opened and never follows the page; what is
// typed is read on the Jump Server as a browser's address bar reads it.
let PAGE_TYPED='';
const urlBar=n=>`<form class="urlbar" onsubmit="event.preventDefault();pageGo(this.elements.to.value)">
  <button type="button" class="btn icon ghost" onclick="pageGo('back')" aria-label="Back" title="Back">${I.prev}</button>
  <button type="button" class="btn icon ghost" onclick="pageGo('forward')" aria-label="Forward" title="Forward">${I.next}</button>
  <input id="pageurl" name="to" type="text" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" aria-label="Address"
    placeholder="${esc(connWhere(n.connection))}" value="${esc(PAGE_TYPED)}" oninput="PAGE_TYPED=this.value">
</form>`;
function pageGo(to){
  to=to.trim();
  if(!to)return;
  if(to!=='back'&&to!=='forward'){const box=document.getElementById('pageurl');if(box)box.blur()}
  linkCall('page.update',{to}).catch(fail);
}

function page(n){
  const pol=devicePolicy(n);
  const wall=declined(n);
  const online=tryable(n);
  // The Shell, or a Jump Device's page or terminal, is drawn in the screen's
  // place: sessionMount puts it in.
  const sessioned=sessionShown(n);
  const state=sessioned?sessionState():screenState();
  const termOff=sessioned&&!n.protocol&&pol.commands==='off';
  const slot=sessioned&&!termOff&&online&&!wall;
  const screen=wall
    ?`<div class="accempty">${ackWall(...wall)}</div>`
    :!online?`<div class="accempty"><div class="wait" id="retryin">${retryWords()}</div></div>`
    :termOff?`<div class="accempty">${offLink(pol,'does not allow the Shell.')}</div>`
    :sessioned?'':consolePanel(n,pol);
  const modes=modesOf(n,pol);
  return `<div class="acc">
    <header class="acctop">
      ${GUEST?'':`<a class="btn icon ghost" href="${consoleAt('devices')}" onclick="backToList(event)" aria-label="Back to Devices" title="Back to Devices">${I.prev}</a>`}
      <div class="accname"><b>${esc(n.name)}</b>${faces()}</div>
      ${onPage(n.protocol)&&online&&!wall?urlBar(n):''}
      ${!wall&&modes.length>1?`<div class="seg accmodes" role="group" aria-label="View">${modes.map(([m,,label])=>
        `<button type="button" class="${modeOf(n)===m?'on':''}" aria-pressed="${modeOf(n)===m}" onclick="setMode('${m}')">${label}</button>`).join('')}</div>`:''}
      <button type="button" class="btn icon ghost acctoolsbtn" aria-label="More" title="More"
        onclick="this.nextElementSibling.classList.toggle('open')">${I.more}</button>
      <div class="acctools" onclick="if(event.target!==this)this.classList.remove('open')">
      ${online&&!wall?viewControls(n,pol):''}
      ${clearable(n,slot,online,wall)?`<button class="btn icon" type="button" onclick="sessionClear()" aria-label="Clear session" title="Clear session">${I.clear}</button>`:''}
      ${wall?'':`<button type="button" class="btn icon${CONNECT_OVERLAY==='details'?' p':''}" aria-pressed="${CONNECT_OVERLAY==='details'}"
        onclick="connectPanel('details')" aria-label="Details" title="Details">${I.info}</button>`}
      ${mayInvite()?`<button type="button" class="btn icon" onclick="inviteOpen()" aria-label="Invite" title="Invite">${I.invite}</button>`:''}
      </div>
    </header>
    <div class="accmain">
      ${wall?'':rail(n,pol)}
      <div class="accscreen"${slot?' id="sessionslot"':''}>${online&&!wall?`<span id="screenstate" class="screennote ${state}">${esc(sessioned?sessionLine():screenLine())}</span>`:''}${screen}</div>
      ${CONNECT_OVERLAY&&!wall?`<section class="accdrawer" aria-label="${PANELS[CONNECT_OVERLAY]}">
        <div class="drawhead"><h2>${PANELS[CONNECT_OVERLAY]}</h2>${panelHead()}
          <button type="button" class="btn icon ghost" aria-label="Close ${PANELS[CONNECT_OVERLAY]}"
            onclick="connectPanel('')">${I.x}</button></div>
        <div class="drawbody${CONNECT_OVERLAY==='files'&&FILES_DRAG?' filedrop':''}" data-panel="${CONNECT_OVERLAY}">${panelBody(n,pol)}</div>
      </section>`:''}
    </div>
  </div>`;
}

// How far down each panel was scrolled. A render replaces the panel, every 5 s
// for Metrics and every 100 ms while a file moves, so the position is kept here
// and put back. Chat scrolls itself, opens at the newest, and stays at the
// newest while it is there.
const PANEL_AT={};
function panelScroll(app,keep){
  const body=app.querySelector('.drawbody');
  if(!body)return;
  const key=body.dataset.panel;
  const own=key==='chat'?body.querySelector('#chatlines'):null;
  const box=own||body;
  if(!keep)box.scrollTop=PANEL_AT[key]??(own?1e9:0);
  else PANEL_AT[key]=own&&box.scrollHeight-box.clientHeight-box.scrollTop<4?1e9:box.scrollTop;
}

function render(){
  const app=document.getElementById('app');
  const had=document.activeElement;
  const focused=had&&had.id&&('value' in had)?{id:had.id,at:had.selectionStart,to:had.selectionEnd}:null;
  panelScroll(app,true);

  const n=DEVICE;
  if(!BOOTED)app.innerHTML=`<div class="acc"><div class="accempty"><div class="wait"></div></div></div>`;
  else if(FAULT||!n)app.innerHTML=`<div class="acc"><div class="accempty"><div class="empty">
      <b>${FAULT?esc(FAULT):'No Such Device'}</b>
      ${GUEST||GUEST_TOKEN?'':`<a class="btn" href="${consoleAt('devices')}" onclick="backToList(event)">Back to Devices</a>`}</div></div></div>`;
  else{app.innerHTML=page(n);if(sessionShown(n))sessionMount();else rdpMount()}
  panelScroll(app,false);

  if(focused){
    const again=document.getElementById(focused.id);
    if(again){again.focus();try{again.setSelectionRange(focused.at,focused.to)}catch(e){}}
  }
  if(ACK)app.insertAdjacentHTML('beforeend',ackModal(ACK));
  if(ASK)app.insertAdjacentHTML('beforeend',askModal(ASK));
  if(INSTALL&&!ASK)app.insertAdjacentHTML('beforeend',installModal(INSTALL));
  if(INVITING&&!ASK)app.insertAdjacentHTML('beforeend',inviteModal(INVITING));
  if(CONN_EDIT&&!ASK)app.insertAdjacentHTML('beforeend',connModal(CONN_EDIT));
  if(HOST_KEY&&!ASK)app.insertAdjacentHTML('beforeend',hostKeyModal(HOST_KEY));
  app.querySelectorAll('dialog').forEach(d=>{if(!d.open)d.showModal()});
  copyable(app);
  placeSuggests();
  paintBars(app);
  if(!n)return;
  document.title=n.name+' · ViewScale';

  // The settings, then this Device, before anything on it is shown.
  if(!ACK&&!declined(n))ackForSettings()||ackForConnect(n);
  const allowed=connectAllowed(n);

  // A render replaces the page, which takes the canvas out of it.
  if(SCREEN_CANVAS&&SCREEN_ON)screenCanvas();
  paintZoom();paintCursor();
  // The channel opens with the page, and the screen on it unless somebody
  // paused it.
  if(allowed&&!FAULT&&!LINK&&!LINK_RETRY&&!['offline','refused','declined','ended'].includes(LINK_STATE))startLink(n.id);
  if(linkOpen()&&!SCREEN_ON&&!SCREEN_RETRY&&screenWanted())screenStart();
}

// Whether a channel to the connection shown is tried: its daemon while it is
// online, and a Web, SSH or RDP connection always, whatever its port said a
// minute ago. Its Jump Server answers, as the app server does, if it is not.
const tryable=n=>n.status==='online'||Boolean(n.protocol);
// Whether anything on this Device may be shown now: what is written for a
// person agreed to, and the Device there.
const connectAllowed=n=>!ACK&&!declined(n)&&tryable(n);

// ---- chat ----
// Chat rides the channel, which opens with the page, because a line can arrive
// unasked.
let CHAT_LINES=[],CHAT_NOTE='',CHAT_DRAFT='',CHAT_UNREAD=0;

// A short, quiet chime for a line somebody else said. Made with Web Audio, so
// no file ships. A browser lets a page play only after the person has used it,
// so the context is made on the first click or key; a line before that is
// silent.
let CHIME_CTX=null;
function chimeArm(){
  try{CHIME_CTX=CHIME_CTX||new AudioContext();CHIME_CTX.resume()}catch(e){return}
  document.removeEventListener('pointerdown',chimeArm,true);
  document.removeEventListener('keydown',chimeArm,true);
}
document.addEventListener('pointerdown',chimeArm,true);
document.addEventListener('keydown',chimeArm,true);
function chime(){
  if(!CHIME_CTX||CHIME_CTX.state!=='running')return;
  const t=CHIME_CTX.currentTime;
  [[659.25,0],[880,0.075]].forEach(([hz,after])=>{
    const tone=CHIME_CTX.createOscillator(),level=CHIME_CTX.createGain();
    tone.type='sine';tone.frequency.value=hz;
    level.gain.setValueAtTime(0.0001,t+after);
    level.gain.exponentialRampToValueAtTime(0.06,t+after+0.01);
    level.gain.exponentialRampToValueAtTime(0.0001,t+after+0.075);
    tone.connect(level);level.connect(CHIME_CTX.destination);
    tone.start(t+after);tone.stop(t+after+0.08);
  });
}

function chatSaid(method,q){
  if(method==='chat.said'){
    if(!q.message)return;
    const lines=[q.message];
    CHAT_LINES=CHAT_LINES.concat(lines);
    // Only what somebody said is unread. ViewScale's own lines -- who joined, a
    // file put on the computer -- are in the thread but not counted.
    if(CONNECT_OVERLAY!=='chat')CHAT_UNREAD+=lines.filter(m=>m.side!=='system').length;
    // Somebody else's line, never my own and never ViewScale's.
    if(lines.some(m=>m.side!=='system'&&!chatMine(m)))chime();
    // Drawing the dialog again replaces the box being typed in, so the cursor
    // is put back where it was rather than left on the close button.
    const typing=document.activeElement&&document.activeElement.id==='chatbox';
    render();chatToEnd();
    if(typing)document.getElementById('chatbox')?.focus();
  }
}

async function chatSend(){
  const box=document.getElementById('chatbox');
  const said=box?box.value.trim():'';
  if(!said||!linkOpen())return;
  box.value='';CHAT_DRAFT='';
  linkCall('chat.create',{text:said}).catch(e=>{CHAT_NOTE=e.message;render()});
  // Nothing is drawn here: the Device records it and hands it back, so what
  // is on screen is what was actually kept rather than what was hoped.
}

function chatKey(event){
  if(event.key==='Enter'&&!event.shiftKey){event.preventDefault();chatSend()}
}
function chatDraft(el){CHAT_DRAFT=el.value}
function chatToEnd(){
  const list=document.getElementById('chatlines');
  if(list)list.scrollTop=list.scrollHeight;
}

const chatWhen=at=>stamp(at);
function chatWho(m,deviceName){
  if(m.side==='device')return m.who||deviceName;
  return m.who||(m.side==='agent'?'An agent':'Somebody');
}
// A line is mine when a person said it from this account: the Device names
// the account each line came from.
const chatMine=m=>m.side==='person'&&Boolean(ME_USER)&&m.user_id===ME_USER.id;

function chatBody(n){
  if(!n)return '';
  // ViewScale's own line -- who joined, a file put there -- is the fact alone,
  // under nobody's name, set apart from what people say.
  const lines=CHAT_LINES.map(m=>m.side==='system'
    ?`<div class="said system"><span class="hint">${esc(chatWhen(m.at))}</span> ${esc(m.text)}</div>`
    :`<div class="said ${esc(m.side)}${chatMine(m)?' mine':''}">
      <div class="saidwho">${esc(chatWho(m,n.name))}<span class="hint">${esc(chatWhen(m.at))}</span></div>
      <div class="saidtext">${esc(m.text)}</div>
    </div>`).join('');
  const body=`<div id="chatlines" class="chatlines">${
    lines||stateLine('empty')}</div>
    ${CHAT_NOTE?`<p class="hint warn">${esc(CHAT_NOTE)}</p>`:''}
    ${linkOpen()
      ?`<div class="chatsend">
          <textarea id="chatbox" rows="2" placeholder="Message"
            oninput="chatDraft(this)" onkeydown="chatKey(event)">${esc(CHAT_DRAFT)}</textarea>
          ${btn('Send','p','chatSend()')}
        </div>`
      :`<p class="hint ${LINK_STATE==='offline'?'warn':''}">${esc(linkWord())}</p>`}`;
  return body;
}

// ---- files ----
let FILES_NOTE='',FILES_LIST=[],
    // Where the list on screen came from, and what is above it.
    FILES_AT='',FILES_UP='',FILES_BUSY=false,FILES_TYPED=null,FILES_KEEP_NOTE=false,
    // The person at the computer is being asked to allow files (ask.waiting),
    // until the Device answers the ask that was held for it.
    FILES_WAITING=false,
    // One transfer at a time, either way: {way,name,size,got,digest,...}.
    FILES_MOVING=null,
    // A transfer the direct path took down, waiting to say why (channelDropped).
    FILES_DROPPED=null,
    // Files dropped on the panel waiting their turn, each with the folder it
    // was dropped on; what a drop has to say, kept while the rest go; and
    // whether files are being dragged over the panel now.
    FILES_QUEUE=[],FILES_LINES=[],FILES_DRAG=false,
    // A folder coming down: its files, the one on its way, and what has come.
    FILES_FOLDER=null;

const FILE_CHUNK=64*1024;
// Whether the folder may be reached, as the Device said when the channel
// opened: allowed, or asked of the person at the computer at the first file
// action. It checks again on every ask.
const filesMay=()=>linkOpen()&&LINK.may.files!=='off';
// Where the panel goes: back where it was, or to the top. Windows has a drive
// list there; a Unix device has one root, so it opens on the contents of /
// rather than a lone "/" row nobody would click first.
const filesHome=()=>FILES_AT||(DEVICE&&DEVICE.os==='windows'?'':'/');

// How much of a file is on its way at a time, either way: as much as the path
// will take.
const FILE_AHEAD=16*1024*1024;

// A files call, its reply handled under its own name; a refusal before
// anything moved is a failure of the file it named.
function filesAsk(method,params){
  if(!linkOpen())return;
  linkCall(method,params).then(q=>filesSaid(method,q),
    e=>filesSaid('files.failed',{name:method==='files.list'?'':params.name,reason:e.message}));
}

// Somewhere on the Device. An empty path asks for the roots.
function filesGo(path){
  if(!linkOpen())return;
  FILES_BUSY=true;
  filesAsk('files.list',{path:path||''});
  render();
}

// Removing something is the one thing in this panel that cannot be taken back,
// so it is asked about by name.
function filesDelete(path,name){
  if(!linkOpen())return;
  ask({title:'Delete '+name+'?',
    body:path+' is removed from this Device. It does not go to a recycle bin, '
      +'and nothing here brings it back.',
    ok:'Delete',danger:true,
    go:()=>{FILES_NOTE='';filesAsk('files.delete',{name:path});render()}});
}

function filesSaid(method,q){
  const moving=FILES_MOVING;
  // Whatever answers the ask held for approval ends the wait for it.
  const waited=FILES_WAITING;
  if(['files.list','files.failed','files.put','files.delete','files.get'].includes(method))FILES_WAITING=false;
  switch(method){
    case 'files.list':
      // A big folder comes in pages: each one after the first is added to
      // what is shown, and the next is asked for while there is one.
      FILES_LIST=q.from?FILES_LIST.concat(q.files||[]):(q.files||[]);
      FILES_AT=q.path||'';FILES_UP=q.parent||'';FILES_TYPED=null;
      if(q.next){filesAsk('files.list',{path:FILES_AT,from:q.next});break}
      FILES_BUSY=false;
      // A refresh after a send or a delete keeps its confirmation on screen; a
      // plain navigation clears whatever line was there.
      if(FILES_KEEP_NOTE)FILES_KEEP_NOTE=false;else{FILES_NOTE='';FILES_LINES=[]}
      break;
    case 'files.get':
      // The Device has agreed to send, and sends only as far as it is asked.
      FILES_MOVING={way:'down',name:q.name,size:Number(q.size)||0,got:0,asked:0,
        digest:String(q.digest),parts:[],folder:!!FILES_FOLDER};
      filesMore();
      break;
    case 'files.sent':
      // An empty file has no last piece to finish on.
      if(moving&&moving.way==='down'&&moving.got>=moving.size)filesSave(moving);
      return;
    case 'files.put':
      // It is expecting the bytes now.
      if(moving&&moving.way==='up'){moving.ready=true;filesPace()}
      if(waited)render();
      return;
    case 'files.got':
      // How much has landed: the progress shown, and how far beyond it the next
      // stretch may go.
      if(moving&&moving.way==='up'){
        moving.got=Math.max(moving.got,Number(q.got)||0);
        filesProgress();filesPace();
      }
      return;
    case 'files.received':
      FILES_MOVING=null;
      FILES_NOTE='Sent: '+(q.path||q.name)+'.';
      FILES_KEEP_NOTE=true;filesGo(FILES_AT);
      filesNext();
      break;
    case 'files.delete':
      FILES_NOTE='Deleted: '+(q.name||'')+'.';
      FILES_KEEP_NOTE=true;filesGo(FILES_AT);
      break;
    case 'files.failed':{
      // The transfer, when it names the file on its way; a folder or a delete
      // when not, which leaves a transfer going.
      const mine=moving&&String(q.name||'')===String(moving.name);
      if(mine){FILES_MOVING=null;FILES_FOLDER=null}
      FILES_BUSY=false;
      filesNotDone(mine&&moving.dropped?moving.name:'',String(q.reason||''));
      return;
    }
    default:return;
  }
  render();
}

// A piece of a file on its way in, already opened.
async function filesChunk(bytes){
  const moving=FILES_MOVING;
  if(!moving||moving.way!=='down')return;
  moving.parts.push(bytes);
  moving.got+=bytes.length;
  if(moving.got<moving.size){filesMore();filesProgress();return}
  await filesSave(moving);
}

// Asks for the next stretch of a file on its way in once a quarter of the last
// has landed, and for the rest of it once that is all there is.
function filesMore(){
  const moving=FILES_MOVING;
  if(!moving||moving.way!=='down')return;
  const stretch=FILE_AHEAD;
  const upto=Math.min(moving.size,moving.got+stretch);
  if(upto<=moving.asked||(upto-moving.asked<stretch/4&&upto<moving.size))return;
  moving.asked=upto;
  linkSay('files.more',{upto});
}

// The whole of it is here.
async function filesSave(moving){
  if(FILES_MOVING===moving)FILES_MOVING=null;
  // Typed, or the browser sniffs it and saves Dockerfile as Dockerfile.txt.
  const blob=new Blob(moving.parts,{type:'application/octet-stream'});
  // The digest is the whole reason a transfer can be trusted: a file that is
  // quietly a few bytes short is worse than one that never arrived.
  {
    const sum=await crypto.subtle.digest('SHA-256',await blob.arrayBuffer());
    const hex=[...new Uint8Array(sum)].map(b=>b.toString(16).padStart(2,'0')).join('');
    if(hex!==moving.digest.toLowerCase()){
      FILES_NOTE='File checksum mismatch.';FILES_FOLDER=null;
      render();filesNext();return;
    }
  }
  if(moving.folder&&FILES_FOLDER){filesFolderGot(new Uint8Array(await blob.arrayBuffer()));return}
  // The path came back as it was asked for; a saved file wants only the name.
  const saveAs=FILES_SAVE_AS||String(moving.name).split(/[\\/]/).pop()||'download';
  saveBlob(blob,saveAs);
  FILES_NOTE='Saved: '+saveAs+'.';
  render();filesNext();
}

function saveBlob(blob,name){
  const url=URL.createObjectURL(blob);
  const a=document.createElement('a');
  a.href=url;a.download=name;
  document.body.appendChild(a);a.click();a.remove();
  setTimeout(()=>URL.revokeObjectURL(url),10000);
}

// A whole path now, not a name in one folder.
function filesGet(path,saveAs){
  if(!filesMay()||FILES_MOVING)return;
  FILES_NOTE='';FILES_SAVE_AS=saveAs||'';
  filesAsk('files.get',{name:path});
  render();
}
let FILES_SAVE_AS='';

// A folder comes down as a zip made here: its files are listed, fetched one by
// one as any file is, and stored in the zip under the folder's name. At most
// FOLDER_MAX files and folders, since all of it is held in the page's memory
// until the zip is saved.
const FOLDER_MAX=10;
async function filesGetFolder(path){
  if(!filesMay()||FILES_MOVING||FILES_FOLDER)return;
  const name=String(path).replace(/[\\/]+$/,'').split(/[\\/]/).pop()||'folder';
  const moving=FILES_MOVING={way:'list',name:path};
  FILES_NOTE='';render();
  const want=[],folders=[{path,rel:name}];
  let count=0;
  try{
    while(folders.length){
      const folder=folders.shift();
      let from=0;
      do{
        const q=await linkCall('files.list',{path:folder.path,from});
        if(FILES_MOVING!==moving)return;
        for(const f of q.files||[]){
          if(++count>FOLDER_MAX)throw new Error('Folder exceeds '+FOLDER_MAX+' files and folders.');
          const item={path:filesJoin(folder.path,f.name),rel:folder.rel+'/'+f.name};
          (f.dir?folders:want).push(item);
        }
        from=q.next||0;
      }while(from);
    }
  }catch(e){
    if(FILES_MOVING===moving){FILES_MOVING=null;FILES_NOTE=e.message;render()}
    return;
  }
  FILES_MOVING=null;
  if(!want.length){FILES_NOTE='Folder is empty.';render();return}
  FILES_FOLDER={name,want,got:[]};
  filesFolderNext();
}

// The folder's next file, or the zip once every one has come.
function filesFolderNext(){
  const folder=FILES_FOLDER;
  if(!folder)return;
  const next=folder.want[folder.got.length];
  if(next){filesAsk('files.get',{name:next.path});render();return}
  FILES_FOLDER=null;
  saveBlob(zipStored(folder.got),folder.name+'.zip');
  FILES_NOTE='Saved: '+folder.name+'.zip.';
  render();filesNext();
}

function filesFolderGot(bytes){
  const folder=FILES_FOLDER;
  folder.got.push({name:folder.want[folder.got.length].rel,bytes});
  filesFolderNext();
}

// A name in a folder, joined the way the folder's own path is written.
const filesJoin=(at,name)=>at
  ? at.replace(/[\\/]+$/,'')+(at.includes('/')&&!at.includes('\\')?'/':'\\')+name
  : name;

// A zip of files stored as they are, uncompressed, so it needs no library.
// Names are UTF-8 (flag 0x800). Ten files under 2 GB each stay inside the
// 4 GB a plain zip can describe.
const CRC_TABLE=(()=>{
  const t=new Uint32Array(256);
  for(let n=0;n<256;n++){let c=n;for(let k=0;k<8;k++)c=c&1?0xEDB88320^(c>>>1):c>>>1;t[n]=c>>>0}
  return t;
})();
function crc32(bytes){
  let c=~0;
  for(let i=0;i<bytes.length;i++)c=CRC_TABLE[(c^bytes[i])&255]^(c>>>8);
  return ~c>>>0;
}
function zipStored(files){
  const now=new Date(),enc=new TextEncoder();
  const time=(now.getHours()<<11)|(now.getMinutes()<<5)|(now.getSeconds()>>1);
  const date=((now.getFullYear()-1980)<<9)|((now.getMonth()+1)<<5)|now.getDate();
  const local=[],central=[];
  let at=0;
  for(const f of files){
    const name=enc.encode(f.name),crc=crc32(f.bytes),size=f.bytes.length;
    const h=new DataView(new ArrayBuffer(30));
    h.setUint32(0,0x04034b50,true);h.setUint16(4,20,true);h.setUint16(6,0x800,true);
    h.setUint16(10,time,true);h.setUint16(12,date,true);h.setUint32(14,crc,true);
    h.setUint32(18,size,true);h.setUint32(22,size,true);h.setUint16(26,name.length,true);
    local.push(h,name,f.bytes);
    const c=new DataView(new ArrayBuffer(46));
    c.setUint32(0,0x02014b50,true);c.setUint16(4,20,true);c.setUint16(6,20,true);c.setUint16(8,0x800,true);
    c.setUint16(12,time,true);c.setUint16(14,date,true);c.setUint32(16,crc,true);
    c.setUint32(20,size,true);c.setUint32(24,size,true);c.setUint16(28,name.length,true);c.setUint32(42,at,true);
    central.push(c,name);
    at+=30+name.length+size;
  }
  const size=central.reduce((n,p)=>n+p.byteLength,0);
  const e=new DataView(new ArrayBuffer(22));
  e.setUint32(0,0x06054b50,true);e.setUint16(8,files.length,true);e.setUint16(10,files.length,true);
  e.setUint32(12,size,true);e.setUint32(16,at,true);
  return new Blob([...local,...central,e],{type:'application/zip'});
}

// A folder stops while it is zipped and while its zip moves: the Device's
// answer is what ends it here. An upload stops here at once, with the files
// dropped after it: nothing more is sent, and the Device removes what landed.
function filesCancel(){
  const moving=FILES_MOVING;
  if(!moving||moving.stopping)return;
  moving.stopping=true;
  FILES_FOLDER=null;
  // A folder still being listed has nothing on its way to stop.
  if(moving.way==='list'){FILES_MOVING=null;FILES_NOTE='Cancelled.';render();return}
  if(linkOpen())linkSay('files.cancel',{});
  if(moving.way==='up'){
    FILES_MOVING=null;FILES_QUEUE=[];
    FILES_NOTE='Cancelled.';
  }
  render();
}

// Sending starts by saying what is coming and waiting to be told the Device is
// ready for it: the far end has to make the part file and check the name before
// a byte is worth sealing.
async function filesPut(file,into=FILES_AT,dropped=false){
  if(!filesMay()||!file||FILES_MOVING)return;
  if(file.size>2*1024*1024*1024){filesNotDone(dropped?file.name:'','File exceeds 2 GB.');return}
  // Before the read, which is slow for a large file: nothing else starts meanwhile.
  const moving=FILES_MOVING={way:'up',name:file.name,size:file.size,got:0,sent:0,ready:false,dropped};
  render();
  try{
    const buffer=await file.arrayBuffer();
    const sum=await crypto.subtle.digest('SHA-256',buffer);
    moving.bytes=new Uint8Array(buffer);
    moving.digest=[...new Uint8Array(sum)].map(b=>b.toString(16).padStart(2,'0')).join('');
  }catch(err){
    if(FILES_MOVING!==moving)return;
    FILES_MOVING=null;
    filesNotDone(dropped?file.name:'','Browser could not read the file.');
    return;
  }
  if(FILES_MOVING!==moving)return;
  filesAsk('files.put',{into,name:file.name,size:file.size,digest:moving.digest});
  render();
}

// Something that did not happen. One of several dropped files says which, and
// keeps saying so while the rest go.
function filesNotDone(dropped,why){
  if(dropped)FILES_LINES.push(dropped+': '+why);else FILES_NOTE=why;
  render();filesNext();
}

// The next dropped file, once nothing is moving.
function filesNext(){
  if(FILES_MOVING||!FILES_QUEUE.length)return;
  if(!filesMay()){FILES_QUEUE=[];return}
  const next=FILES_QUEUE.shift();
  filesPut(next.file,next.into,true);
}

// A progress bar nobody can read faster than this, and a page that is rebuilt
// whole every time it is drawn.
const PROGRESS_EVERY=100;
let FILES_PAINTED=0;
function filesProgress(force){
  const t=Date.now();
  if(!force&&t-FILES_PAINTED<PROGRESS_EVERY)return;
  FILES_PAINTED=t;
  render();
}

// Sent a stretch at a time: the Device says how much has landed, and no more
// than a stretch goes beyond that, so a file never queues up ahead of the
// screen anywhere between here and there.
async function filesPace(){
  const moving=FILES_MOVING;
  if(!moving||moving.way!=='up'||!moving.ready||moving.pacing)return;
  moving.pacing=true;
  try{
    while(FILES_MOVING===moving&&moving.sent<moving.size
      &&moving.sent-moving.got<FILE_AHEAD){
      const end=Math.min(moving.sent+FILE_CHUNK,moving.size);
      const slice=moving.bytes.subarray(moving.sent,end);
      moving.sent=end;
      if(!await linkPut(true,FRAME_FILE,slice))return;
    }
  }finally{moving.pacing=false}
}

function filesPicked(input){
  const file=input.files&&input.files[0];
  if(file){FILES_NOTE='';FILES_LINES=[];filesPut(file)}
  input.value='';
}

// What was dropped on the panel goes one file after another into the folder
// showing now, wherever the panel has gone by the time each one's turn comes.
// A folder arrives looking like a file, and only its entry says otherwise; the
// entries are readable only during the drop.
function filesDropped(data){
  const files=[];
  let folders=false;
  for(const item of data.items){
    if(item.kind!=='file')continue;
    const entry=item.webkitGetAsEntry&&item.webkitGetAsEntry();
    if(entry&&entry.isDirectory){folders=true;continue}
    const file=item.getAsFile();
    if(file)files.push({file,into:FILES_AT});
  }
  if(!FILES_MOVING){FILES_NOTE='';FILES_LINES=[]}
  const refused="Folders can't be uploaded.";
  if(folders&&!FILES_LINES.includes(refused))FILES_LINES.push(refused);
  FILES_QUEUE.push(...files);
  render();filesNext();
}

// The panel takes dragged files where the file picker is. Everywhere else on
// the page they are held back too, or the browser leaves the Device to open
// the file. A drag of text is left alone, for the fields that take it.
const filesDragged=e=>!!e.dataTransfer&&[...e.dataTransfer.types].includes('Files');
const filesZone=()=>document.querySelector('.drawbody[data-panel="files"]');
function filesOver(e){
  const zone=filesZone();
  return !!zone&&zone.contains(e.target)&&filesMay()&&!!FILES_AT;
}
function filesDragShown(on){
  if(FILES_DRAG===on)return;
  FILES_DRAG=on;
  const zone=filesZone();
  if(zone)zone.classList.toggle('filedrop',on);
}
document.addEventListener('dragover',e=>{
  if(!filesDragged(e))return;
  e.preventDefault();
  const over=filesOver(e);
  e.dataTransfer.dropEffect=over?'copy':'none';
  filesDragShown(over);
});
document.addEventListener('dragleave',e=>{if(!e.relatedTarget)filesDragShown(false)});
document.addEventListener('drop',e=>{
  if(!filesDragged(e))return;
  e.preventDefault();
  filesDragShown(false);
  if(filesOver(e))filesDropped(e.dataTransfer);
});

const fileSize=n=>sizeOf(n);

// The folder as a list and nothing else: the way up is the first row, as it is
// in any file browser, a folder opens, a file comes down, either comes down by
// its Download button, and sending a file here is Upload in the panel's head or
// dragging it on.
function filesBody(n){
  if(!linkOpen())return `<p class="hint ${LINK_STATE==='offline'?'warn':''}">${esc(linkWord())}</p>`;
  const may=filesMay();
  const joined=name=>filesJoin(FILES_AT,name);
  const moving=FILES_MOVING;
  // Up goes to a real parent, or on Windows from a drive root back to the drive
  // list. A Unix device has one root, so / has nothing above it.
  const up=FILES_AT&&(FILES_UP||n.os==='windows')?`<div class="filerow"><button type="button" class="fileopen" onclick="${call('filesGo',String(FILES_UP))}"
      aria-label="Up to the folder above">${I.up}<span class="filename">..</span></button></div>`:'';
  const rows=FILES_LIST.map(f=>{
    const path=joined(f.name);
    const get=!may?'':f.dir?call('filesGetFolder',String(path)):call('filesGet',String(path),String(f.name));
    const open=f.dir?call('filesGo',String(path)):get;
    return `<div class="filerow">
      <button type="button" class="fileopen" ${open?`onclick="${open}"`:'disabled'}
        aria-label="${f.dir?'Open':'Download'} ${esc(f.name)}">${f.dir?I.folder:I.file}
        <span class="filename">${esc(f.name)}</span>
        ${f.dir?'':`<span class="m">${fileSize(f.size)}</span>`}</button>
      ${may?`<button type="button" class="btn icon ghost" aria-label="Download ${esc(f.name)}"
        onclick="${get}">${I.downloads}</button>`:''}
      ${may&&FILES_AT?`<button type="button" class="btn icon ghost" aria-label="Delete ${esc(f.name)}"
        onclick="${call('filesDelete',String(path),String(f.name))}">${I.trash}</button>`:''}
    </div>`;}).join('');
  // The path is a field: type or paste one and press Enter to go there.
  return `<input id="filepath" class="filepath mono" value="${esc(FILES_TYPED??FILES_AT)}" placeholder="This computer"
      aria-label="Path" autocomplete="off" spellcheck="false" oninput="FILES_TYPED=this.value"
      onkeydown="if(event.key==='Enter'){event.preventDefault();filesGo(this.value.trim())}">
    <div class="filelist">${up}${FILES_WAITING?`<div class="wait">Waiting for approval…</div>`
      :FILES_BUSY?`<div class="wait"></div>`
      :rows||`<div class="fileempty m">Empty</div>`}</div>
    ${!moving?'':moving.way==='list'?`<div class="field"><label><span class="spin"></span> Listing…</label>
      <span class="hint">${esc(moving.name)}</span></div>`
      :`<div class="field"><label>${moving.way==='down'?'Receiving':'Sending'} ${esc(moving.name)}${moving.folder&&FILES_FOLDER?` (${FILES_FOLDER.got.length+1} of ${FILES_FOLDER.want.length})`:''}</label>
      <div class="tilebar"><span data-fill="${moving.size?Math.round((moving.got/moving.size)*100):0}"></span></div>
      <span class="hint">${fileSize(moving.got)} of ${fileSize(moving.size)}</span></div>`}
    ${moving&&(moving.way==='list'||moving.folder||moving.way==='up')&&!moving.stopping?btn('Cancel','filesend','filesCancel()'):''}
    ${FILES_NOTE?`<p class="hint ${FILES_NOTE.startsWith('Saved')||FILES_NOTE.startsWith('Sent')?'':'warn'}">${esc(FILES_NOTE)}</p>`:''}
    ${FILES_LINES.map(line=>`<p class="hint warn">${esc(line)}</p>`).join('')}`;
}

// Upload, in the panel's head: there when a folder is open that a file can go
// to and nothing is on its way.
const filesUpload=()=>filesMay()&&FILES_AT&&!FILES_MOVING?`<input type="file" id="filespick" hidden onchange="filesPicked(this)">
  <button type="button" class="btn p right" onclick="document.getElementById('filespick').click()">${I.upload}Upload</button>`:'';

// ---- the computer's sound ----
// One way: what the computer plays, as blocks of IMA ADPCM at the rate the
// Device says, each one whole on its own. A browser plays nothing until
// somebody clicks, so it starts from the Sound button, and it stays on across
// a channel dropping or the capture failing until it is pressed again. The
// sound comes as it is asked for, as the screen's pictures do: frames are
// kept asked for ahead, and a Device with none asked for sends none.
let SOUND_ON=false,SOUND_NOTE='',SOUND_CTX=null,SOUND_RATE=24000,SOUND_AT=0,
    // Asking again after the capture failed under it, and how many times since
    // sound last came.
    SOUND_AGAIN=null,SOUND_TRIES=0,
    // Frames asked for and not yet arrived.
    SOUND_ASKS=0;
const ADPCM_INDEX=[-1,-1,-1,-1,2,4,6,8,-1,-1,-1,-1,2,4,6,8];
const ADPCM_STEP=[7,8,9,10,11,12,13,14,16,17,19,21,23,25,28,31,34,37,41,45,50,55,60,66,73,80,88,97,
  107,118,130,143,157,173,190,209,230,253,279,307,337,371,408,449,494,544,598,658,724,796,876,963,
  1060,1166,1282,1411,1552,1707,1878,2066,2272,2499,2749,3024,3327,3660,4026,4428,4871,5358,5894,
  6484,7132,7845,8630,9493,10442,11487,12635,13899,15289,16818,18500,20350,22385,24623,27086,29794,32767];

function soundToggle(){
  clearTimeout(SOUND_AGAIN);SOUND_AGAIN=null;SOUND_TRIES=0;
  if(SOUND_ON){
    SOUND_ON=false;SOUND_AT=0;
    if(linkOpen())linkSay('audio.stop',{});
    return render();
  }
  // Made on the click, which is what lets it play.
  try{SOUND_CTX=SOUND_CTX||new AudioContext();SOUND_CTX.resume()}
  catch(e){return soundNote('Browser does not support audio decoding.')}
  SOUND_ON=true;SOUND_NOTE='';
  if(linkOpen())soundStart();
  render();
}

// The sound asked for: started, or why not, in the shape a stop has.
function soundStart(){
  linkCall('audio.start').then(q=>soundSaid('audio.start',q),
    e=>soundSaid('audio.stopped',{reason:e.message,final:!e.passing}));
}

// A refusal is a toast, and stays in Details and on the button.
function soundNote(text){
  SOUND_ON=false;SOUND_AT=0;SOUND_NOTE=text;
  toast(text);
  render();
}

// A stop that is final -- refused, or switched off -- turns it off until it is
// pressed again. Any other is the capture failing under it, whatever its
// words: it stays on and is asked for again, sooner at first and then less
// often, or by linkUp if the channel goes meanwhile.
function soundSaid(method,q){
  if(method==='audio.start'){SOUND_RATE=Number(q.rate)||24000;SOUND_ASKS=0;return soundAsk()}
  if(method!=='audio.stopped'||!SOUND_ON)return;
  if(q.final){
    const r=String(q.reason||'');
    return soundNote(r.charAt(0).toUpperCase()+r.slice(1)+(/[.!?]$/.test(r)?'':'.'));
  }
  clearTimeout(SOUND_AGAIN);
  SOUND_AGAIN=setTimeout(()=>{SOUND_AGAIN=null;if(SOUND_ON&&linkOpen())soundStart()},
    backoff(SOUND_TRIES++));
}

// How many frames are kept asked for ahead: a round trip's worth at 50 a
// second and a few more, between 10 and 50. They are asked for again once half
// have arrived, so the asks are a few a second rather than one a frame.
const soundAhead=()=>Math.min(50,Math.max(10,Math.ceil(SCREEN_RTT/1000*50)+5));
function soundAsk(){
  const n=soundAhead()-SOUND_ASKS;
  if(SOUND_ON&&n*2>=soundAhead()&&linkOpen()){SOUND_ASKS+=n;linkSay('audio.ask',{n})}
}

// Each frame is queued to play just after the one before, a little behind the
// present, so a frame arriving late does not leave a gap; one that has fallen
// too far behind is caught up rather than played late.
function soundPlay(bytes){
  SOUND_ASKS=Math.max(0,SOUND_ASKS-1);
  soundAsk();
  if(!SOUND_ON||!SOUND_CTX)return;
  SOUND_TRIES=0;
  const samples=adpcmDecode(bytes);
  if(!samples.length)return;
  const buffer=SOUND_CTX.createBuffer(1,samples.length,SOUND_RATE);
  buffer.copyToChannel(samples,0);
  const now=SOUND_CTX.currentTime;
  if(SOUND_AT<now+0.02||SOUND_AT>now+0.5)SOUND_AT=now+0.12;
  const source=SOUND_CTX.createBufferSource();
  source.buffer=buffer;source.connect(SOUND_CTX.destination);source.start(SOUND_AT);
  SOUND_AT+=buffer.duration;
}

// A block is four bytes of state -- the predictor, little-endian, then the step
// index -- and 20 ms of samples, two a byte, the first in the low four bits.
function adpcmDecode(bytes){
  const per=4+SOUND_RATE/100;
  const blocks=Math.floor(bytes.length/per);
  const out=new Float32Array(blocks*(per-4)*2);
  let o=0;
  for(let at=0;at<blocks*per;at+=per){
    let predictor=((bytes[at]|bytes[at+1]<<8)<<16)>>16,index=Math.min(88,bytes[at+2]);
    for(let i=at+4;i<at+per;i++){
      for(let half=0;half<2;half++){
        const code=half?bytes[i]>>4:bytes[i]&15;
        const step=ADPCM_STEP[index];
        let delta=step>>3;
        if(code&4)delta+=step;
        if(code&2)delta+=step>>1;
        if(code&1)delta+=step>>2;
        predictor=Math.max(-32768,Math.min(32767,code&8?predictor-delta:predictor+delta));
        index=Math.max(0,Math.min(88,index+ADPCM_INDEX[code]));
        out[o++]=predictor/32768;
      }
    }
  }
  return out;
}

// ---- who is on this Device ----
// Everybody with a channel open here, one entry a channel, as the Device says
// whenever somebody comes or goes.
let PEOPLE=[];
const CLIENTS=[['browser','Person'],['api','API Key'],['agent','Agent']];
function peopleSaid(q){
  PEOPLE=Array.isArray(q.people)?q.people:[];
  // Somebody came or went: an invitee may be among them.
  if(INVITING||CONNECT_OVERLAY==='people')invitesRead();
  render();
}
// One row an account, with what it is on this Device with: "Person, Agent".
// Mine is the row of the account signed in here.
function peopleRows(){
  const by=new Map(),me=ME_USER?ME_USER.id:'';
  for(const p of PEOPLE){
    const key=p.user_id||p.who||'';
    const row=by.get(key)||{who:p.who||'Somebody',on:new Set(),mine:Boolean(me)&&p.user_id===me};
    row.on.add(p.client);
    by.set(key,row);
  }
  return [...by.entries()].map(([key,r])=>({key,who:r.who,mine:r.mine,
    on:CLIENTS.filter(([c])=>r.on.has(c)).map(([,label])=>label).join(', ')||'Person'}));
}
// Everybody else on it, as faces beside the name, as the window on the
// computer draws them: initials, AI for an account here only as an agent, and
// a person with their agent as one entry, the AI face tucked behind theirs.
// Three at most, two on a phone, then +N; none when nobody else is. Pressing
// them opens who is on it.
const facesShown=()=>matchMedia('(max-width:760px)').matches?2:3;
function faces(){
  const others=peopleRows().filter(r=>!r.mine);
  if(!others.length)return '';
  const face=r=>{
    const on=r.on.split(', ');
    if(on.length===1&&on[0]==='Agent')return '<span class="face agent">AI</span>';
    const mine=`<span class="face">${esc(faceLetters(r.who))}</span>`;
    return on.includes('Agent')?`<span class="facepair"><span class="face agent">AI</span>${mine}</span>`:mine;
  };
  const shown=facesShown(),more=others.length-shown;
  return `<button type="button" class="faces${CONNECT_OVERLAY==='people'?' on':''}" onclick="connectPanel('people')"
    aria-label="People" title="${esc(others.map(r=>r.who).join(', '))}">${others.slice(0,shown).map(face).join('')}${
    more>0?`<span class="face more">+${more}</span>`:''}</button>`;
}
const faceLetters=who=>initials(who)||'?';
// Somebody on by an invite has Remove beside them, to whoever may remove it,
// as in the Invite dialog: it ends the invite and disconnects them. A
// guest's channel is named by its invite, a member's by their account.
function peopleBody(){
  const rows=peopleRows();
  if(!GUEST&&INVITES===null)invitesRead();
  const inviteOf=r=>!r.mine&&(INVITES||[]).find(i=>i.user_id?i.user_id===r.key:i.id===r.key);
  const said=r=>{
    const i=inviteOf(r);
    return i&&mayRemove(i)?`<div class="row">${esc(r.on)}${btn('Remove','d',call('inviteRemove',i.id))}</div>`:esc(r.on);
  };
  return rows.length?`<div class="rows">${rows.map(r=>fact(esc(r.who)+(r.mine?' <span class="m">(you)</span>':''),said(r))).join('')}</div>`:stateLine('empty');
}

// ---- sharing ----
// Under the people on the Device, the invites open on it, and Invite: one
// more member, or a guest with a link, let on for as long as whoever invited
// them stays connected. A member who reaches the Device for good invites
// from here while connected, any role; a guest link is a Power User's and up.
// Somebody here only by an invite, and a guest, invites nobody. Nothing is
// emailed: a guest's link is shown once, to copy.
const RANK_OF={limited:0,operator:1,power:2,admin:3,owner:4};
const myRank=()=>RANK_OF[myRole()]??-1;
const mayInvite=()=>!GUEST&&!!DEVICE&&!DEVICE.sharedBy&&linkOpen();
const mayGuest=()=>myRank()>=RANK_OF.power;
const invitesPath=()=>`/devices/${encodeURIComponent(DEVICE_ID)}/invites`;

// The Device's open invites: read when People is drawn with none held, and
// again whenever somebody comes or goes there, or one is made or removed.
let INVITES=null,INVITES_READING=false;
async function invitesRead(){
  if(GUEST||!DEVICE||INVITES_READING)return;
  INVITES_READING=true;
  try{INVITES=(await readAll(invitesPath(),'invites',{ended_at:null,resolve:true})).invites}
  catch(e){INVITES=INVITES||[]}
  INVITES_READING=false;
  render();
}
// A member as they are named everywhere: their name with their address, or
// the address alone. A guest is the name they were invited under.
const memberName=u=>personName(u)?`${personName(u)} <${u.email}>`:u.email||'Somebody';
const inviteeName=i=>i.user_id?(i.user?memberName(i.user):'Somebody'):`${i.name} (guest)`;
// Its host removes one, and a Power User and up any.
const mayRemove=i=>i.invited_by_id===(ME_USER||{}).id||myRank()>=RANK_OF.power;
// The invites open on it, at the top of the Invite dialog, each with Remove.
function invitesBlock(){
  if(GUEST)return '';
  const rows=(INVITES||[]).map(i=>fact(esc(inviteeName(i)),mayRemove(i)?btn('Remove','d',call('inviteRemove',i.id)):'')).join('');
  return rows?namedPanel('Invites',rows):'';
}
async function inviteRemove(id){
  try{await api(`${invitesPath()}/${encodeURIComponent(id)}`,{method:'DELETE'})}
  catch(e){return fail(e)}
  INVITES=null;invitesRead();
}

// The Invite dialog, as it stands: Member or Guest, the member found and
// chosen or the guest's name, and, once a guest link is made, the link.
let INVITING=null,INVITE_TYPING=null;
function inviteOpen(){
  INVITING={kind:'member',q:'',found:null,chosen:'',name:'',note:'',link:''};
  INVITES=null;invitesRead();
  inviteSearch('');
}
function inviteClose(){clearTimeout(INVITE_TYPING);INVITING=null;render()}
function inviteKind(kind){
  if(!INVITING)return;
  INVITING.kind=kind==='guest'&&mayGuest()?'guest':'member';
  INVITING.note='';
  render();
}
// The members who could be invited, asked for once the typing stops.
function inviteSearch(value){
  if(!INVITING)return;
  INVITING.q=value;
  clearTimeout(INVITE_TYPING);
  const q=value.trim();
  INVITE_TYPING=setTimeout(async()=>{
    try{
      const r=await api(`/members?`+qs({invitable_to:DEVICE_ID,q,limit:20}));
      if(INVITING&&INVITING.q.trim()===q)INVITING.found={q,members:(r.members||[]).map(m=>({...m,id:m.user_id}))};
    }catch(e){fail(e)}
    render();
  },q?250:0);
  render();
}
function inviteChoose(id){if(INVITING)INVITING.chosen=id}
async function inviteGo(){
  const a=INVITING;
  if(!a)return;
  const body=a.kind==='guest'?{name:a.name.trim()}:{user_id:a.chosen};
  if(!(body.name||body.user_id))return;
  try{
    const r=await api(invitesPath(),{method:'POST',body});
    INVITES=null;
    if(r.link){a.link=r.link;a.note='';render()}else inviteClose();
  }catch(e){fail(e)}
}
async function inviteCopy(){
  const a=INVITING;
  if(!a)return;
  try{await navigator.clipboard.writeText(a.link);a.note='Copied.'}
  catch(e){a.note='Browser denied clipboard write.'}
  render();
}
function inviteModal(a){
  const found=a.found&&a.found.q===a.q.trim()?a.found.members:null;
  const member=a.kind==='member';
  const body=a.link
    ?field('Link',`<input class="mono" readonly aria-label="Link" value="${esc(a.link)}" onfocus="this.select()">`)
    :panel(
      mayGuest()?pickRow('Kind',`<select id="invKind" onchange="inviteKind(this.value)">${
        pickOptions([['member','Member'],['guest','Guest']],a.kind,PAIRS)}</select>`):'',
      member
        ?pickRow('Member',`<input id="invSearch" autocomplete="off" spellcheck="false" placeholder="Search…"
            value="${esc(a.q)}" oninput="inviteSearch(this.value)">`)
        :pickRow('Name',`<input id="invName" autocomplete="off" value="${esc(a.name)}" oninput="INVITING.name=this.value">`),
      member?(!found?stateLine('reading'):found.map(u=>`<label class="check">
          <input type="radio" name="invMember" value="${esc(u.id)}" ${a.chosen===u.id?'checked':''} onchange="inviteChoose(this.value)">
          <span>${esc(memberName(u))}</span></label>`).join('')||(a.q.trim()?'<div class="r"><span class="m">None found.</span></div>':'')):'');
  return `<dialog class="ask" oncancel="event.preventDefault();inviteClose()">
    <form onsubmit="event.preventDefault();hold(this.querySelector('[type=submit]'),()=>{return ${a.link?'inviteCopy()':'inviteGo()'}})">
    <div class="mhead"><h2>Invite</h2>${closeX('inviteClose()')}</div>
    <div class="mbody">${a.link?'':invitesBlock()}${body}${a.note?`<p class="hint">${esc(a.note)}</p>`:''}</div>
    <div class="mfoot"><div class="right">${a.link?'':btn('Cancel','','inviteClose()')}
      <button class="btn p" type="submit">${a.link?'Copy':'Invite'}</button></div></div>
  </form></dialog>`;
}

// ---- which screen ----
let SCREENS=[],SCREEN_SHOWING='',SCREENS_NOTE='',SCREEN_PICKING=null;

const screensReady=()=>linkOpen()&&SCREEN_ON;
function askScreens(){
  if(!screensReady())return;
  linkCall('screens.list').then(tookScreens,e=>{SCREENS_NOTE=e.message;render()});
}
function pickScreen(id){
  if(!screensReady())return;
  SCREENS_NOTE='';SCREEN_PICKING=id;
  linkCall('screens.update',{chosen:id}).then(tookScreens,e=>{SCREENS_NOTE=e.message;SCREEN_PICKING=null;render()});
  render();
}
// The Device answering.
function tookScreens(q){
  if(Array.isArray(q.screens))SCREENS=q.screens;
  SCREEN_SHOWING=q.chosen||'';
  if(SCREEN_PICKING!==null&&SCREEN_PICKING===SCREEN_SHOWING){
    SCREEN_PICKING=null;
    // The picture is about to be a different shape, so the magnifier's idea of
    // where it was looking is no longer about anywhere.
    zoomReset();
    if(CONNECT_OVERLAY==='screens')CONNECT_OVERLAY='';
  }
  render();
}
function forgetScreens(){SCREENS=[];SCREEN_SHOWING='';SCREENS_NOTE='';SCREEN_PICKING=null}

const screenSize=s=>`${s.w} × ${s.h}`;
// Every monitor together is the box they all fit in, which is the picture that
// comes back when no single one is chosen.
const wholeDesk=list=>({
  w:Math.max(...list.map(s=>s.x+s.w))-Math.min(...list.map(s=>s.x)),
  h:Math.max(...list.map(s=>s.y+s.h))-Math.min(...list.map(s=>s.y)),
});
function screensBody(n){
  if(!n)return '';
  const row=(id,name,note,on)=>`<button class="btn screenpick ${on?'on':''}" type="button"
    ${SCREEN_PICKING!==null?'disabled':''}
    onclick="hold(this,()=>{return ${call('pickScreen',String(id))}})">
    <span class="screenpickname"><b>${esc(name)}</b>
      <span class="hint">${esc(note)}</span></span>
    ${on?b('Showing','ok'):''}</button>`;
  const many=SCREENS.length>1;
  const body=`<div class="rows">
    ${many?row('','All Screens',
        `${SCREENS.length} monitors side by side, ${screenSize(wholeDesk(SCREENS))}`,
        SCREEN_SHOWING==='')
      :''}
    ${SCREENS.map(s=>row(s.id,s.name,screenSize(s),
      // With one screen, all of them and that one are the same picture, so the
      // row says it is showing whichever way the Device happens to put it.
      SCREEN_SHOWING===s.id||(!many&&SCREEN_SHOWING===''))).join('')}
  </div>
  ${SCREENS_NOTE?`<p class="hint warn">${esc(SCREENS_NOTE)}</p>`:''}`;
  return body;
}

// Chords a browser will not hand over.
const HOTKEYS=[
  ['ctrl+alt+delete','Ctrl + Alt + Del'],
  ['ctrl+shift+escape','Task Manager'],
  ['win','Start'],
  ['win+r','Run'],
  ['win+e','File Explorer'],
  ['win+l','Lock'],
  ['alt+tab','Alt + Tab'],
  ['alt+f4','Alt + F4'],
  ['ctrl+escape','Ctrl + Esc'],
  ['printscreen','Print Screen'],
];

// What the picture itself does, icons in the top bar: Control, Sound and
// Pause. Control starts on wherever the Policy gives it; off, the screen is
// watched without a click reaching it.
function viewControls(n,pol){
  if(sessionShown(n)||pol.view==='off'||!SCREEN_ON&&!SCREEN_PAUSED)return '';
  const going=['live','connecting'].includes(screenState());
  return `${pol.control!=='off'?`<button id="ctrlbtn" type="button" class="btn icon ${CONTROL?'p':''}" aria-pressed="${CONTROL}"
      onclick="toggleControl();render()" aria-label="Control" title="Control">${I.pointer}</button>`:''}
    ${!n.protocol?`<button id="soundbtn" type="button" class="btn icon ${SOUND_ON?'p':''}" aria-pressed="${SOUND_ON}"
      aria-label="Sound" title="${esc(SOUND_NOTE||'Sound')}" onclick="soundToggle()">${SOUND_ON?I.sound:I.muted}</button>`:''}
    <button id="playbtn" type="button" class="btn icon" onclick="screenToggle()" aria-label="${going?'Pause':'Play'}" title="${going?'Pause':'Play'}">${going?I.pause:I.play}</button>`;
}

function toolsPanel(n,pol){
  if(pol.view==='off'){
    return offLink(pol,'does not allow watching this screen.');
  }
  if(pol.control==='off'){
    return `<div class="empty"><b>Watching Only</b>
      ${policyRef(pol)} allows this
      screen to be watched, not used. Keys and text are refused.</div>`;
  }
  // The keys come first: a desktop's, which a page has no use for.
  return (DEVICE&&onPage(DEVICE.protocol)?'':`<h3>Keys</h3>
    <div class="keys">${HOTKEYS.map(([key,label])=>
      `<button class="btn" type="button" onclick="${call('sendHotkey',key)}">${esc(label)}</button>`).join('')}</div>`)
    +field('Type',
      `<textarea id="toolstext" rows="4" spellcheck="false"></textarea>`)
    +`<div class="row">
      ${btn('Type','p','sendTyped()')}
      ${btn('Copy from Device','','copyFromScreen()')}
    </div>
`;
}

// Raising this Device to administrator is a panel of its own, there when the
// Policy allows it or the Device is already elevated. An elevated Device
// shows that it is; it is ended at the computer, not here.
let ELEVATED=false;
// Which way in, where the Policy allows both (Elevate is Allow): Prompt,
// answered at the computer, or Credentials, an administrator's name and
// password typed here.
let ELEVATE_HOW='prompt';
// An elevated session is a session: once the Device reads as installed, it
// is an install, with no session left to end.
const elevatedSession=n=>{if(n&&n.installed)ELEVATED=false;return ELEVATED};
// Elevate is shown while it can be done: a channel open, the Policy not off,
// and the Device neither elevated already nor running as system.
const elevateShown=n=>Boolean(n)&&!elevatedSession(n)&&n.runAs!=='system'&&linkOpen()&&LINK.may.elevate!=='off';
const elevateWithCredentials=()=>linkOpen()&&LINK.may.elevate==='allow'&&ELEVATE_HOW==='credentials';
function elevatePanel(n){
  const level=linkOpen()?LINK.may.elevate:'off';
  const said='<div id="elevatesaid" class="hint"></div>';
  if(!elevateShown(n))return '';
  const how=(k,label)=>`<button type="button" class="${ELEVATE_HOW===k?'on':''}" aria-pressed="${ELEVATE_HOW===k}"
    onclick="${call('elevateHow',k)}">${label}</button>`;
  return `${level==='allow'?`<div class="row"><div class="seg" role="group" aria-label="Elevate">${how('prompt','Prompt')}${how('credentials','Credentials')}</div></div>`:''}
    ${elevateWithCredentials()?`<div class="pick"><span>Administrator</span><input id="elevUser" autocomplete="off" spellcheck="false"></div>
      <div class="pick"><span>Password</span><input id="elevPass" type="password" autocomplete="off"></div>`:''}
    <div class="row">${btn('Elevate','','elevateDevice()')}</div>${said}`;
}
function elevateHow(k){
  ELEVATE_HOW=k;
  render();
  if(k==='credentials'){const u=document.getElementById('elevUser');if(u)u.focus()}
}
function elevateSaid(text,colour){
  const el=document.getElementById('elevatesaid');
  if(!el)return;
  el.textContent=text;
  el.style.color=colour||'';
}

// Asked on the sealed channel. Prompt has the computer ask whoever is at it,
// on its own secure desktop; Credentials uses the name and password typed
// above, once. The Device says how it went.
function elevateDevice(){
  if(!linkOpen())return elevateSaid(linkWord(),'var(--warn)');
  if(!elevateWithCredentials()){
    linkCall('elevation.create',{mode:'prompt'}).then(elevated,e=>elevateSaid(e.message,'var(--bad)'));
    return elevateSaid('');
  }
  const u=document.getElementById('elevUser'),p=document.getElementById('elevPass');
  const user=u?u.value.trim():'',pass=p?p.value:'';
  linkCall('elevation.create',{mode:'credentials',username:user,password:pass}).then(elevated,e=>elevateSaid(e.message,'var(--bad)'));
  if(p)p.value='';
  elevateSaid('Elevating…');
}
function elevated(){ELEVATED=true;render()}

// Every one of these needs the screen on: input goes to what is being watched.
function toolsReady(){
  if(screensReady()&&CONTROL)return true;
  toast(SCREEN_ON
    ?'the keyboard is not being sent - press Ctrl+Alt+Esc on the screen to take it back'
    :'watch the screen first: keys and text go to what is being watched');
  return false;
}

function sendHotkey(key){
  if(!toolsReady())return;
  // Sent, not done: what the Device makes of it comes back on the channel, and
  // lands here as soon as it does.
  sendInput([{type:'key',key}]);
}

function sendTyped(){
  const box=document.getElementById('toolstext');
  const text=box?box.value:'';
  if(!toolsReady())return;
  typeOut(text);
  box.value='';
}

// Ctrl+V on the screen.
let COPY_ASK=null;
// Asks the Device what it has copied.
// Copy from Device puts what the Device copied in the Type box.
let COPY_TO_BOX=false;
function copyFromScreen(){
  if(!linkOpen())return;
  COPY_TO_BOX=true;
  clipboardCall({});
}
// The clipboard asked about or written, its reply handled with the rest of
// what the Device says about the screen.
function clipboardCall(params){
  linkCall(params.text!=null?'clipboard.update':'clipboard.read',params).then(q=>screenSaid('clipboard',q),
    e=>screenSaid('clipboard',{reason:e.message}));
}

// What the Device copied, on its way into this browser's clipboard.
async function tookClipboard(text){
  if(!text)return;
  try{
    await navigator.clipboard.writeText(text);
    return;
  }catch(e){}
  // Refused: the text is put where it can be copied by hand, in the Tools
  // panel, which is opened to show it.
  if(CONNECT_OVERLAY!=='tools')connectPanel('tools');
  const box=document.getElementById('toolstext');
  if(box)box.value=text;
  toast('Browser denied clipboard read.');
}

// A paste puts the text on the Device's own clipboard and presses Ctrl+V there
// once the Device says it has it: whole, in one go, whatever keyboard layout
// that computer has.
let PASTING=false;
async function pasteToScreen(text){
  if(!CONTROL||!linkOpen()||!text)return;
  PASTING=true;
  clipboardCall({text});
}

// The Device has the text: press paste at its end.
function pasteLanded(){
  if(!PASTING)return;
  PASTING=false;
  sendInput([{type:'key_up',key:'shift'},{type:'key_up',key:'alt'},
             {type:'key_down',key:'ctrl'},{type:'key',key:'v'},{type:'key_up',key:'ctrl'}]);
}

// Split rather than sent whole: one enormous event is one enormous burst of
// keystrokes at the far end, and a window that cannot keep up drops the rest.
function typeOut(text){
  const events=[];
  for(const part of String(text).split(/\r\n|\r|\n/)){
    for(let at=0;at<part.length;at+=80)events.push({type:'type',text:part.slice(at,at+80)});
    events.push({type:'key',key:'enter'});
  }
  events.pop();
  for(let at=0;at<events.length;at+=8)sendInput(events.slice(at,at+8));
}

function consolePanel(n,pol){
  if(pol.view==='off')
    return `<div class="accempty">${offLink(pol,'does not allow watching this screen.')}</div>`;
  // On a touch screen the picture is a trackpad, so it carries a cursor of its
  // own -- and the phone's keyboard has to be asked for, because there is no
  // key to press to summon it.
  const seg=(on,label,go)=>`<button type="button" class="${on?'on':''}" aria-pressed="${on}" onclick="${go}">${label}</button>`;
  if(n.protocol==='rdp'&&RDP.form)return '<div id="rdpslot" class="jumphost"></div>';
  return `<div id="screenwrap" class="screenwrap"></div>
    ${COARSE&&pol.control!=='off'?`<i id="screencursor" class="screencursor" hidden></i>
      <input id="screenkeys" class="screenkeys" ${NOT_A_LOGIN} autocomplete="off" autocapitalize="off"
        autocorrect="off" spellcheck="false" aria-label="Type on this Device"
        oninput="softText(this)" onkeydown="softKey(event)">
      <div class="acctouch">
        <div class="seg" role="group" aria-label="Touch">${seg(!TOUCH_DIRECT,'Trackpad',TOUCH_DIRECT?'touchMode()':'')}${seg(TOUCH_DIRECT,'Direct',TOUCH_DIRECT?'':'touchMode()')}</div>
        <span class="right"></span>
        ${TOUCH_DIRECT?'':`<button type="button" class="btn icon" aria-label="Zoom" onclick="zoomStep()">${I.zoom}</button>`}
        <button type="button" class="btn icon" aria-label="Keyboard" onclick="screenKeyboard()">${I.keys}</button>
      </div>`:''}`;
}

const SEALING=(()=>{try{return Boolean(crypto?.subtle?.deriveBits)}catch(e){return false}})();
const enc=new TextEncoder(),dec=new TextDecoder();
const tob64=b=>btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');
const fromb64=t=>Uint8Array.from(atob(t.replace(/-/g,'+').replace(/_/g,'/')),c=>c.charCodeAt(0));

async function newViewerKey(){
  const pair=await crypto.subtle.generateKey({name:'X25519'},true,['deriveBits']);
  const raw=new Uint8Array(await crypto.subtle.exportKey('raw',pair.publicKey));
  return {pair,raw,pub:tob64(raw)};
}
const peerKey=raw=>crypto.subtle.importKey('raw',raw,{name:'X25519'},false,[]);

async function sharedWith(mine,theirRaw){
  return new Uint8Array(await crypto.subtle.deriveBits(
    {name:'X25519',public:await peerKey(theirRaw)},mine.privateKey,256));
}
async function aesKey(shared,salt,info){
  const base=await crypto.subtle.importKey('raw',shared,'HKDF',false,['deriveKey']);
  return crypto.subtle.deriveKey({name:'HKDF',hash:'SHA-256',salt,info:enc.encode(info)},
    base,{name:'AES-GCM',length:256},false,['encrypt','decrypt']);
}

// The channel's keys, from this page's viewer key and the key the Device made
// for this channel alone. Neither is kept past the channel.
async function channelKeys(mine,deviceKey,channelId){
  const shared=await sharedWith(mine.pair,fromb64(deviceKey));
  const salt=enc.encode(channelId);
  return {
    fromDevice:await aesKey(shared,salt,'viewscale-channel-2\nto-viewer'),
    toDevice:await aesKey(shared,salt,'viewscale-channel-2\nto-device'),
  };
}
async function openBytes(key,raw){
  return new Uint8Array(await crypto.subtle.decrypt(
    {name:'AES-GCM',iv:raw.slice(0,12)},key,raw.slice(12)));
}

// ---- the channel ----
// One channel to the Device for as long as this page is open. The screen, its
// input and clipboard, chat and files all ride it, each checked against the
// Policy by the Device when it is used, and the app server records it once.
//
// Everything on it after it opens is sealed, both ways: one byte saying what
// the rest is -- a message, a picture of the screen, part of a file -- then the
// rest, sealed whole. The app server reads none of it, not even which message it is.
// There is no unsealed way: a channel whose keys cannot be made is closed,
// never used in the clear.
const FRAME_MESSAGE=1,FRAME_PICTURE=2,FRAME_FILE=3,FRAME_AUDIO=5;

// The channel while it is open or opening, and what it is doing in a word:
// '' (none yet, or between tries), 'opening', 'waiting' (for the person at the
// computer to let it in), 'open', 'offline', 'refused' or 'declined' (not let
// in).
let LINK=null,LINK_STATE='',LINK_TRIES=0,LINK_RETRY=null,LINK_NOTE='';
const linkOpen=()=>Boolean(LINK&&LINK.keys&&LINK.ws&&LINK.ws.readyState===1);
// For a panel that needs it open.
const linkWord=()=>({offline:'Offline.',waiting:'Waiting for approval…',refused:'',declined:''})[LINK_STATE]??'Connecting…';

// A channel that drops is asked for again, sooner at first, then less often.
const backoff=tries=>Math.min(30000,2000*Math.pow(1.6,Math.min(tries,8)));

// How long a channel waits to be let in once the Device says it is asking the
// person at the computer: the minute it asks for, and a few seconds for its
// answer to arrive. The app server closes it first.
const APPROVAL_WAIT=65000;

// Where the channel is opened, with a viewer key made for it alone. A viewer of
// null means none could be made; the app server refuses a person's channel without
// one.
async function channelAddress(deviceId){
  // A guest's channel opens on the guest's Connection, whatever member's
  // sign-in this browser also holds.
  const at=GUEST?`/api/guests/${encodeURIComponent(GUEST)}/connect`:`/api/devices/${deviceId}/connect`;
  const url=new URL(at,location.href);
  url.protocol=url.protocol==='https:'?'wss:':'ws:';
  if(DEVICE&&DEVICE.connection)url.searchParams.set('connection',DEVICE.connection.id);
  let viewer=null;
  if(SEALING){
    try{viewer=await newViewerKey();url.searchParams.set('viewerKey',viewer.pub)}catch(err){viewer=null}
  }
  return {url,viewer};
}

async function startLink(deviceId){
  const device=DEVICE&&DEVICE.id===deviceId?DEVICE:N(deviceId);
  if(device&&!tryable(device)){LINK_STATE='offline';render();return}
  const link={ws:null,keys:null,may:{commands:'off',view:'off',control:'off',files:'off',elevate:'off'},feed:null,timer:null,waited:false,
    ice:[],direct:null,directTries:0,setups:0,again:null,urgent:[],bulk:[],pumping:false,wake:null,calls:new Map(),called:0};
  LINK=link;LINK_STATE='opening';
  const {url,viewer}=await channelAddress(deviceId);
  if(LINK!==link)return;
  if(!viewer)return linkRefused();
  const ws=new WebSocket(url);
  ws.binaryType='arraybuffer';
  link.ws=ws;
  const heard=channelInbox(link,viewer);
  ws.onmessage=async e=>{
    const opened=await heard(e.data);
    if(opened===undefined||LINK!==link)return;
    if(!opened)return linkRefused();
    linkUp(link);
  };
  ws.onclose=()=>{if(LINK===link)linkDown()};
  // A socket can sit in CONNECTING for as long as the app server takes to hear back
  // from the Device.
  link.timer=setTimeout(()=>{if(LINK===link&&!link.keys)linkDown()},12000);
}

// The Device is asking the person at the computer to let this channel in: it
// says so, and waits for the answer rather than giving up.
function linkWaiting(link){
  LINK_STATE='waiting';LINK_NOTE='Waiting for approval…';link.waited=true;
  clearTimeout(link.timer);
  link.timer=setTimeout(()=>{if(LINK===link&&!link.keys){LINK_NOTE='Approval timed out.';linkDeclined()}},APPROVAL_WAIT);
  render();
}

// Not let in: the answer is said, and the person at the computer is not asked
// again until play is pressed.
function linkDeclined(){
  const link=LINK;
  if(link){LINK=null;linkClose(link)}
  LINK_STATE='declined';LINK_NOTE=LINK_NOTE||'Approval timed out.';
  screenOff(false);SCREEN_PAUSED=true;SCREEN_STOP=LINK_NOTE;
  toast(LINK_NOTE);
  render();
}

// Open: what this client may use is known, a direct path is worth offering,
// and whatever was on before the channel last went comes back.
function linkUp(link){
  LINK_STATE='open';LINK_TRIES=0;LINK_NOTE='';
  clearTimeout(link.timer);
  linkDirect(link);
  // The Policy the Device holds is the one it enforces, whatever the app server's
  // copy says.
  if(link.may.view==='off'&&!SCREEN_PAUSED&&devicePolicy(DEVICE).view!=='off'){
    SCREEN_PAUSED=true;SCREEN_STOP='Not allowed.';
  }
  if(CONNECT_OVERLAY==='files')filesGo(filesHome());
  // A directory ends with its channel, so this one is told where the last was.
  if(SOUND_ON){clearTimeout(SOUND_AGAIN);SOUND_AGAIN=null;soundStart()}
  // Which starts the screen, unless somebody paused it.
  render();
}

// The channel went: everything on it stops here, and it is asked for again.
function linkDown(){
  const link=LINK;
  if(!link)return;
  LINK=null;LINK_STATE='';
  linkClose(link);
  screenOff(false);
  if(FILES_MOVING||FILES_DROPPED){FILES_MOVING=null;FILES_FOLDER=null;FILES_NOTE='Disconnected.'}
  FILES_QUEUE=[];
  clearTimeout(FILES_DROPPED);FILES_DROPPED=null;
  FILES_BUSY=false;
  // A command ends with the channel it was asked on.
  if(SESSION.on||SESSION.asked)sessionShut('Disconnected');
  SOUND_AT=0;
  PEOPLE=[];
  render();
  clearTimeout(LINK_RETRY);
  LINK_RETRY=setTimeout(()=>{LINK_RETRY=null;render()},backoff(LINK_TRIES++));
}

// The invite somebody was on ended -- its host left, or it was removed -- and
// the Device's object closed their channel saying so. Whoever was there only
// by that invite has nothing left on this page: the reason is the page, and
// nothing is asked for again.
const INVITE_ENDED=['Host disconnected.','Removed.'];
function linkEnded(reason){
  const link=LINK;
  if(link){LINK=null;linkClose(link)}
  clearTimeout(LINK_RETRY);LINK_RETRY=null;
  screenOff(false);
  PEOPLE=[];
  LINK_STATE='ended';FAULT=reason;
  render();
}

// Keys that cannot be made: nothing goes in the clear, and nothing is asked
// for again until play is pressed.
function linkRefused(){
  const link=LINK;
  if(link){LINK=null;linkClose(link)}
  LINK_STATE='refused';
  screenOff(false);SCREEN_PAUSED=true;SCREEN_STOP='Connection is not end-to-end encrypted.';
  toast(SCREEN_STOP);
  render();
}

function linkClose(link){
  link.calls.clear();
  if(link.ws){
    link.ws.onclose=null;link.ws.onmessage=null;
    try{link.ws.close()}catch(e){}
  }
  clearTimeout(link.again);clearTimeout(link.timer);
  if(link.direct)link.direct.give(false);
  // A sender waiting for room finds the channel gone and drops what it held.
  if(link.wake)link.wake();
  for(const f of link.urgent.splice(0).concat(link.bulk.splice(0)))f.done(false);
}

async function sealBytes(key,bytes){
  const nonce=crypto.getRandomValues(new Uint8Array(12));
  const body=new Uint8Array(await crypto.subtle.encrypt({name:'AES-GCM',iv:nonce},key,bytes));
  const out=new Uint8Array(nonce.length+body.length);
  out.set(nonce);out.set(body,nonce.length);
  return out;
}

// What leaves on the channel goes in two lanes. Messages and input go first;
// file bytes go only when the path they would take has room, so a keystroke
// waits behind at most what is already on its way rather than behind a whole
// file. Each frame is sealed in the order it leaves its lane. Either path may
// hold this much, which keeps a fast one full.
const ROOM=8*1024*1024;

// A message on the channel is JSON-RPC 2.0, and says its audience: what the
// person does here is a person's, and what an agent does through the page's
// tools (webmcp.js) an agent's, held to the agent's levels and logged as an
// agent. linkSay is a notification: it carries no id, and nothing answers it.
const linkMessage=(o,audience)=>enc.encode(JSON.stringify({jsonrpc:'2.0',...o,params:o.params||{},audience:audience||'person'}));
const linkSay=(method,params)=>linkPut(false,FRAME_MESSAGE,linkMessage({method,params}));

// linkCall is a call: numbered, and answered once by a reply with its number.
// It resolves with the result, or rejects with a CallError. One made while the
// channel is down, or still waiting when it goes, never settles: the page is
// showing the channel gone already, and asks again when it is back.
function linkCall(method,params,audience){
  const link=LINK;
  if(!link||!link.keys)return new Promise(()=>{});
  const id=++link.called;
  return new Promise((resolve,reject)=>{
    link.calls.set(id,{resolve,reject});
    linkPut(false,FRAME_MESSAGE,linkMessage({id,method,params},audience));
  });
}

// A reply's error: its words are for the person, and its code says whether
// asking again later can work (passing) or not.
class CallError extends Error{
  constructor(e){super(String(e&&e.message||''));this.code=Number(e&&e.code)||0;this.reason=String(e&&e.reason||'');this.data=e&&e.data||{}}
  get passing(){return this.code===-32001}
}

// One frame for the channel. It resolves true once the frame has gone, so a
// sender of bulk is held back as far as the path is, and false when the channel
// went first. appServerOnly keeps it off the direct path; then runs once it has gone.
function linkPut(bulk,kind,body,appServerOnly,then){
  const link=LINK;
  if(!link||!link.keys)return Promise.resolve(false);
  const plain=new Uint8Array(1+body.length);
  plain[0]=kind;plain.set(body,1);
  return new Promise(done=>{
    (bulk?link.bulk:link.urgent).push({plain,done,appServerOnly,then});
    // Waiting for room is no reason for a message to wait too.
    if(!bulk&&link.wake)link.wake();
    linkPump(link);
  });
}

async function linkPump(link){
  if(link.pumping)return;
  link.pumping=true;
  try{
    while(LINK===link){
      let f=link.urgent.shift();
      if(!f&&link.bulk.length){
        if(linkBuffered(link)<ROOM)f=link.bulk.shift();
        else{await linkRoom(link);continue}
      }
      if(!f)break;
      let sealed;
      try{sealed=await sealBytes(link.keys.toDevice,f.plain)}catch(err){f.done(false);continue}
      if(LINK!==link){f.done(false);break}
      linkOut(link,sealed,f.appServerOnly);
      if(f.then)f.then();
      f.done(true);
    }
  }finally{link.pumping=false}
}

// On the channel's direct path when that is open, through the app server when not.
function linkOut(link,sealed,appServerOnly){
  const d=link.direct;
  if(!appServerOnly&&d&&d.sending&&d.dc.readyState==='open'){
    try{directSend(d.dc,sealed);return}catch(err){d.sending=false}
  }
  if(link.ws.readyState===1)link.ws.send(sealed);
}

const linkDirectNow=link=>{const d=link.direct;return d&&d.sending&&d.dc.readyState==='open'?d:null};
// What the channel has waiting to leave, on whichever path it is using.
function linkBuffered(link){
  const d=linkDirectNow(link);
  return d?d.dc.bufferedAmount:link.ws.bufferedAmount;
}

// Until there may be room: the direct path says when it has some, the app server
// path is looked at again shortly, and anything arriving or anything to send
// is a good moment to look.
function linkRoom(link){
  const d=linkDirectNow(link);
  if(d)d.dc.bufferedAmountLowThreshold=ROOM/2;
  return new Promise(done=>{
    const go=()=>{clearTimeout(t);if(link.wake===go)link.wake=null;done()};
    const t=setTimeout(go,10);
    link.wake=go;
  });
}

// ---- the channel's direct path ----
// Once the channel is open through the app server, this end offers the Device a
// second path straight between them, a WebRTC data channel, and moves its
// frames there when it opens. The same sealed frames travel either way, and
// the offer, the answer and every candidate go sealed on the channel itself,
// so the app server learns nothing it did not before. The ICE servers are the ones
// the app server handed this end when the channel opened, STUN alone. A network
// that lets no pair through keeps the channel on the app server, and a direct path
// that fails later sends each end back to it, and is offered again a while
// after.
//
// Neither end waits to gather its candidates: the offer and the answer go at
// once, and each candidate follows as "p2p.candidate" the moment it is found,
// so a slow STUN answer holds nothing up. Each offer is a
// setup numbered on the channel, which the answer and every candidate carry,
// and whatever belongs to a setup since replaced is dropped.
//
// Order is kept across the move: each end says "p2p.switched" on the app server
// path before it sends directly, and the far end holds what arrives directly
// until that word does. A frame travels as pieces of 16 KiB, each with a byte
// in front saying whether more of it follows.
const DIRECT_PIECE=16384,DIRECT_HOLD=8*1024*1024;
// How many of the Device's candidates a setup takes.
const DIRECT_CANDIDATES=32;
// How long after a direct path drops it is offered again, and how long an
// offer made again may take to open before it counts as not working.
const DIRECT_AGAIN=[10000,30000,60000],DIRECT_OPEN=30000;

function directSend(dc,frame){
  for(let at=0;;at+=DIRECT_PIECE){
    const end=Math.min(at+DIRECT_PIECE,frame.length);
    const piece=new Uint8Array(1+end-at);
    piece[0]=end<frame.length?1:0;
    piece.set(frame.subarray(at,end),1);
    dc.send(piece);
    if(end===frame.length)return;
  }
}

// again says whether this is an offer made after a path dropped. One of those
// that does not open is followed by another, later, for as long as the channel
// lasts: the network that went may take a while to come back. A first offer
// that never opens is a network that does not allow one, and is left there.
async function linkDirect(link,again){
  if(typeof RTCPeerConnection!=='function'||LINK!==link)return;
  const d={pc:new RTCPeerConnection({iceServers:link.ice}),dc:null,sending:false,switched:false,
    held:[],heldSize:0,parts:[],open:false,gone:false,
    setup:++link.setups,offered:false,mine:[],early:[],taken:0,answered:false};
  link.direct=d;
  // Given up, on purpose or because the path went. Only the second, once it had
  // opened, is passed on: frames sent on it just before may have gone with it.
  d.give=lost=>{
    if(d.gone)return;
    const was=d.open;
    d.gone=true;d.sending=false;
    try{d.pc.close()}catch(err){}
    if(link.direct===d)link.direct=null;
    if(LINK===link){
      if(lost&&was)channelDropped();
      if((lost&&was)||(again&&!was)){
        clearTimeout(link.again);
        link.again=setTimeout(()=>linkDirect(link,true),
          DIRECT_AGAIN[Math.min(link.directTries++,DIRECT_AGAIN.length-1)]);
      }
    }
    routeChanged();
  };
  if(again)setTimeout(()=>{if(!d.open)d.give(false)},DIRECT_OPEN);
  d.dc=d.pc.createDataChannel('vs');
  d.dc.binaryType='arraybuffer';
  d.dc.onbufferedamountlow=()=>{if(link.wake)link.wake()};
  d.dc.onopen=()=>{
    if(d.gone||LINK!==link)return;
    d.open=true;link.directTries=0;
    // The word goes on the app server path behind everything sent before it, and
    // only then does anything go direct.
    linkPut(false,FRAME_MESSAGE,linkMessage({method:'p2p.switched'}),true,()=>{
      if(!d.gone&&d.dc.readyState==='open'){d.sending=true;routeChanged();routeRead(d)}
    });
  };
  d.dc.onmessage=e=>directPiece(link,d,new Uint8Array(e.data));
  d.dc.onclose=()=>d.give(true);
  // Quiet is enough to give it up: disconnected comes seconds after the path
  // stops answering, failed only some twenty seconds later.
  d.pc.onconnectionstatechange=()=>{
    if(['disconnected','failed','closed'].includes(d.pc.connectionState))d.give(true)};
  // Each candidate goes the moment it is found, once the offer has: the Device
  // takes candidates only for an offer it has heard.
  d.pc.onicecandidate=e=>{
    const candidate=e.candidate&&e.candidate.candidate;
    if(!candidate||d.gone||LINK!==link)return;
    if(d.offered)linkSay('p2p.candidate',{setup:d.setup,candidate});else d.mine.push(candidate);
  };
  try{
    // The offer as it was made, before gathering began: it goes now.
    const offer=await d.pc.createOffer();
    await d.pc.setLocalDescription(offer);
    if(d.gone||LINK!==link)return;
    linkSay('p2p.offer',{setup:d.setup,sdp:offer.sdp});
    d.offered=true;
    for(const candidate of d.mine)linkSay('p2p.candidate',{setup:d.setup,candidate});
    d.mine=[];
  }catch(err){d.give(false)}
}

// A direct path lost after it carried the channel. Chat carries on; a file on
// its way has a hole in it now, so it stops here and says so, as the Device's
// end does, and the files dropped behind it stay here. A folder still being
// listed has sent nothing to lose. A Device that stops closes its direct paths
// a moment before the app server says the channel went, so the words wait that
// moment: the channel going within it is the channel dropping, and linkDown says
// "Disconnected." instead.
function channelDropped(){
  // The pictures lost with it answered asks the page still counts on its way,
  // and left holes in the canvas: the screen is asked for again, whole.
  if(SCREEN_ON&&linkOpen())screenAgain();
  if(!FILES_MOVING||FILES_MOVING.way==='list')return;
  FILES_MOVING=null;FILES_FOLDER=null;FILES_BUSY=false;FILES_QUEUE=[];
  clearTimeout(FILES_DROPPED);
  FILES_DROPPED=setTimeout(()=>{
    FILES_DROPPED=null;
    if(!FILES_MOVING)FILES_NOTE='Connection dropped partway.';
    render();
  },2000);
  render();
}

// One piece in; a whole frame once its last piece is.
function directPiece(link,d,u){
  if(!u.length)return;
  d.parts.push(u.subarray(1));
  if(u[0]===1)return;
  const size=d.parts.reduce((n,p)=>n+p.length,0);
  const frame=new Uint8Array(size);
  let at=0;for(const p of d.parts){frame.set(p,at);at+=p.length}
  d.parts=[];
  if(d.switched)return link.feed(frame);
  d.held.push(frame);d.heldSize+=frame.length;
  // What was held goes with the path, and the Device sent it.
  if(d.heldSize>DIRECT_HOLD)d.give(true);
}

// The direct path's own words. The answer and the Device's candidates belong to
// the setup they name, and are dropped once a newer offer has replaced it; a
// candidate that arrives before the answer is held until the answer is set.
function directSaid(link,method,q){
  const d=link.direct;
  if(!d)return;
  if(method==='p2p.switched'){
    d.switched=true;
    const held=d.held;d.held=[];d.heldSize=0;
    for(const frame of held)link.feed(frame);
    return;
  }
  if(q.setup!==d.setup)return;
  if(method==='p2p.answer'){
    d.pc.setRemoteDescription({type:'answer',sdp:String(q.sdp||'')}).then(()=>{
      d.answered=true;
      for(const candidate of d.early)directCandidate(d,candidate);
      d.early=[];
    },()=>{});
  }else if(method==='p2p.candidate'&&typeof q.candidate==='string'&&d.taken<DIRECT_CANDIDATES){
    d.taken++;
    if(d.answered)directCandidate(d,q.candidate);else d.early.push(q.candidate);
  }
}
// One of the Device's candidates, for the one section the offer has.
const directCandidate=(d,candidate)=>d.pc.addIceCandidate({candidate,sdpMLineIndex:0}).catch(()=>{});

// The channel's arrivals. The app server's own text says the channel opened: the
// keys are made from it, and answered -- null when they cannot be, which the
// caller closes on. Every frame waits for the keys, is opened and taken in the
// order it came, from either path; one that does not open is dropped.
// undefined is anything else.
//
// Or it says the channel closed -- the Device found it idle, or is going --
// with the socket still open: that is the channel dropping, as a socket that
// closes is.
function channelInbox(link,viewer){
  let ready;
  const keys=new Promise(r=>ready=r);
  let queue=Promise.resolve();
  const inbox=async data=>{
    if(typeof data!=='string'){
      if(METRICS)METRICS.bytes+=data.byteLength;
      if(link.wake)link.wake();
      queue=queue.then(async()=>{
        const k=await keys;
        if(!k||LINK!==link)return;
        let plain;
        try{plain=await openBytes(k.fromDevice,new Uint8Array(data))}catch(err){return}
        return linkHeard(link,plain);
      }).catch(()=>{});
      return undefined;
    }
    let m;try{m=JSON.parse(data)}catch(err){return undefined}
    // Closed before it opened is a refusal -- "Too many open." -- and it is
    // said until the channel is asked for again and opens. One closed while
    // it waited to be let in was not let in, and is not asked for again; nor
    // is one the Policy does not let connect at all.
    if(m&&m.method==='channel.close'){
      // The invite this page was on ended: nothing is asked for again.
      const why=String((m.params||{}).reason||'');
      if(LINK===link&&INVITE_ENDED.includes(why)){linkEnded(why);return undefined}
      if(LINK===link){
        if(!link.keys)LINK_NOTE=String((m.params||{}).reason||'');
        if(!link.keys&&(link.waited||(m.params||{}).code==='not_allowed'))linkDeclined();else linkDown();
      }
      return undefined;
    }
    if(m&&m.method==='channel.waiting'){
      if(LINK===link&&!link.keys)linkWaiting(link);
      return undefined;
    }
    if(!m||m.method!=='channel.open.ok')return undefined;
    const q=m.params||{};
    let k=null;
    if(q.sealed&&q.deviceKey){
      try{k=await channelKeys(viewer,q.deviceKey,q.channelId)}catch(err){k=null}
    }
    if(k){
      link.keys=k;link.feed=inbox;
      // Each a level -- off, prompt or allow -- as this channel stands now: a
      // prompt already allowed this session reads allow.
      link.may={commands:asLevel(q.commands),view:asLevel(q.view),control:asLevel(q.control),
        files:asLevel(q.files),elevate:asLevel(q.elevate)};
      link.ice=Array.isArray(q.ice_servers)?q.ice_servers:[];
    }
    ready(k);
    return k;
  };
  return inbox;
}

// One frame, opened, to whatever it is about.
function linkHeard(link,plain){
  const body=plain.subarray(1);
  if(plain[0]===FRAME_PICTURE){const turn=SCREEN_TURN;return SCREEN_TURN=screenPicture(body,turn)}
  if(plain[0]===FRAME_FILE)return filesChunk(body);
  if(plain[0]===FRAME_AUDIO)return soundPlay(body);
  if(plain[0]===FRAME_SESSION)return sessionBytes(body);
  if(plain[0]!==FRAME_MESSAGE)return;
  let m;try{m=JSON.parse(dec.decode(body))}catch(err){return}
  if(!m||typeof m!=='object')return;
  // A reply, to the call with its number.
  if(m.id!=null&&!m.method){
    const call=link.calls.get(m.id);
    if(!call)return;
    link.calls.delete(m.id);
    return m.error?call.reject(new CallError(m.error)):call.resolve(m.result||{});
  }
  const method=String(m.method||''),q=m.params||{};
  if(method.startsWith('p2p.'))return directSaid(link,method,q);
  if(method.startsWith('chat.'))return chatSaid(method,q);
  if(method.startsWith('files.'))return filesSaid(method,q);
  if(method.startsWith('session.'))return sessionSaid(method,q);
  if(method==='people.list')return peopleSaid(q);
  if(method==='device.elevated')return elevated();
  if(method.startsWith('audio.'))return soundSaid(method,q);
  if(method==='ask.waiting')return askWaiting(q);
  return screenSaid(method,q);
}

let SCREEN_CANVAS=null;

// The frames of a screen are pieces of it, drawn onto what is already there, so
// the canvas outlives any redraw of the page around it: a fresh one would hold
// nothing, and the next piece would land on a black screen.
const TILES='VST1';

function screenCanvas(){
  const wrap=document.getElementById('screenwrap');
  if(!wrap)return null;
  if(!SCREEN_CANVAS){
    SCREEN_CANVAS=document.createElement('canvas');
    SCREEN_CANVAS.id='screenimg';
    SCREEN_CANVAS.className='screenimg';
    SCREEN_CANVAS.draggable=false;
    // A canvas the browser dropped comes back blank.
    SCREEN_CANVAS.addEventListener('contextrestored',screenFull);
  }
  if(!PIP&&SCREEN_CANVAS.parentNode!==wrap){wrap.replaceChildren(SCREEN_CANVAS);paintZoom()}
  return SCREEN_CANVAS;
}

// Resizing a canvas clears it, so this only does so when the size really
// changed, and says whether it did.
function resizeScreen(canvas,w,h){
  if(canvas.width===w&&canvas.height===h)return false;
  canvas.width=w;canvas.height=h;
  return true;
}

// The screen is something the channel carries, started and stopped on it.
// SCREEN_ON is that it has been asked for and not stopped since; paused is that
// somebody pressed pause, or that this Device switched the screen off.
let SCREEN_ON=false,SCREEN_PAUSED=false,SCREEN_LAST=0,SCREEN_WATCH=null,SCREEN_SEEN=0,
  SCREEN_RETRY=null,SCREEN_TRIES=0,SCREEN_FRAMES=0;
// One state, and one line that says it.
let SCREEN_STOP='';          // why it stopped, when it has
// A UAC prompt or the lock screen in front of what the Device captures: the
// picture holds still, and the line says why rather than looking frozen.
let SCREEN_SECURE=false;
let SCREEN_FPS='',SCREEN_TICK=null;
// The pictures asked for and not yet arrived, from screen.started until the
// screen stops or is asked for again. Null meanwhile: a picture arriving then
// answered an ask the start took back, and answers none.
let SCREEN_PACE=null;
// A picture came with no canvas to draw it on, so the next canvas needs the
// whole screen.
let SCREEN_GAP=false;
// The round trip, timed on channel.ping when the screen starts and every 30 s
// while it is on: how many pictures are asked for ahead is worked out from it.
let SCREEN_RTT=0,SCREEN_PING=null,SCREEN_PINGS=null;

// Whether the screen should be on: shown on this page, allowed by the Policy,
// and nobody paused it.

const screenWanted=()=>Boolean(DEVICE)&&(!DEVICE.protocol||pageShown())&&modeOf(DEVICE)==='screen'&&connectAllowed(DEVICE)&&!SCREEN_PAUSED&&!SCREEN_STOP
  &&devicePolicy(DEVICE).view!=='off'&&!RDP.ask;

// An RDP Jump Device with no desktop open asks who to sign in as, in the
// Screen's place. The form is kept here, as the Shell's is (session.js), so a
// redraw never loses what is half typed. The password goes once, sealed, is
// cleared, and is kept nowhere.
function rdpBuild(){
  if(RDP.host)return RDP.host;
  const host=document.createElement('div');
  host.className='jumphost';
  host.innerHTML=`<form class="jumpform" onsubmit="event.preventDefault();rdpConnect()">
    ${pickRow('Username','<input id="rdpUser" autocomplete="off" required>')
      +pickRow('Password','<input id="rdpPass" type="password" autocomplete="off">')}
    <div class="row"><button class="btn p" id="rdpGo" type="submit">Connect</button></div>
  </form>`;
  RDP.host=host;
  return host;
}
function rdpMount(){
  const slot=document.getElementById('rdpslot');
  if(slot)slot.append(rdpBuild());
  rdpPaint();
}
// The form shows only while it waits on the person: while a sign-in is on
// its way the screen's own Connecting… is all there is. A failure is a toast,
// and the form comes back as it was typed.
function rdpPaint(){
  if(!RDP.host)return;
  RDP.host.querySelector('.jumpform').hidden=!RDP.ask;
}
function rdpConnect(){
  RDP.ask=false;RDP.go=true;
  SCREEN_PAUSED=false;SCREEN_STOP='';SCREEN_TRIES=0;
  rdpPaint();
  render();
}
// The sign-in failed, or nobody is signed in: the form waits on the person
// again. Why it failed, where it did, is a toast.
function rdpAsk(why){
  if(why)toast(why);
  RDP.form=true;RDP.ask=true;
  screenOff(false);
  rdpPaint();
  render();
}
// The sign-in the next start carries, once, after Connect.
// A sign-in refused for its certificate is kept until the person answers,
// and goes again, once, with the certificate they trusted.
function rdpSignIn(){
  if(RDP.retry){const again=RDP.retry;RDP.retry=null;RDP.go=false;return again}
  if(!RDP.go||!RDP.host)return {};
  RDP.go=false;
  const pass=RDP.host.querySelector('#rdpPass');
  const said={user:RDP.host.querySelector('#rdpUser').value,password:pass.value};
  pass.value='';
  RDP.sent=said;
  return said;
}

// ---- the host key ----
// An SSH or RDP Jump Device's host showed a key nobody trusted yet, or
// another than the one trusted: the sign-in waits on the person. Trust sends
// it again with that key, which the Device then keeps; Cancel drops it.
let HOST_KEY=null;
const hostKeyRefused=e=>e&&(e.reason==='host_key_new'||e.reason==='host_key_changed');
function hostKeyAsk(e,trust,cancel){
  HOST_KEY={received:String(e.data.received||''),saved:String(e.data.saved||''),trust,cancel};
  render();
}
function hostKeyAnswer(trusted){
  const k=HOST_KEY;HOST_KEY=null;
  if(!k)return;
  if(trusted)k.trust(k.received);else k.cancel();
  render();
}
function hostKeyModal(k){
  const shown=v=>`<div class="code">${esc(v)}</div>`;
  return `<dialog class="ask" oncancel="event.preventDefault();hostKeyAnswer(false)">
    <form onsubmit="event.preventDefault();hostKeyAnswer(true)">
    <div class="mhead"><h2>${k.saved?'Host key changed.':'Host key'}</h2>${closeX('hostKeyAnswer(false)')}</div>
    <div class="mbody">${k.saved?field('Saved',shown(k.saved)):''}${field('Received',shown(k.received))}</div>
    <div class="mfoot"><div class="right">${btn('Cancel','','hostKeyAnswer(false)')}
      <button class="btn p${k.saved?' d':''}" type="submit">Trust</button></div></div>
  </form></dialog>`;
}

// The person at the computer is being asked to allow the screen, or Control on
// it (ask.waiting), until the Device answers: screen.started, screen.stopped
// or screen.control.
let SCREEN_WAITING=false;

// The Device holds something for approval: the person at the computer is
// asked, and the screen or the file list says so meanwhile. A command says so
// in its own status.
function askWaiting(q){
  const kind=String(q.kind||'');
  if(kind==='files'){FILES_WAITING=true;render();return}
  if((kind==='screen_view'||kind==='screen_control')&&SCREEN_ON){SCREEN_WAITING=true;paintStatus()}
}


// Never held across a render: every one of these replaces the page body, so an
// element captured when the screen started is detached by the time a frame
// arrives, and writing to it says nothing to anybody.
// The play button is drawn by a render, and a screen can start or stop without
// one.
function paintPlay(){
  const b=document.getElementById('playbtn');
  if(!b)return;
  const state=screenState();
  const going=state==='live'||state==='connecting';
  b.innerHTML=going?I.pause:I.play;
  b.title=going?'Pause':'Play';
  b.setAttribute('aria-label',b.title);
}

function screenState(){
  if(SCREEN_STOP)return 'stopped';
  // Started with nothing drawn yet is still connecting.
  if(SCREEN_ON)return SCREEN_SEEN?'live':'connecting';
  return screenWanted()&&LINK_STATE!=='offline'?'connecting':'idle';
}

// What the screen says while it is not simply showing: a state and nothing
// else, in the screen's place, or on the picture while it shows. Why
// something failed is said once, in a toast.
function screenLine(){
  switch(screenState()){
    case 'connecting':return SCREEN_WAITING||LINK_STATE==='waiting'?'Waiting for approval…':'Connecting…';
    case 'live':return SCREEN_WAITING?'Waiting for approval…':SCREEN_SECURE?'UAC prompt or lock screen.'
      :CAN_CONTROL?'':'View Only';
    default:return SCREEN_PAUSED&&!SCREEN_STOP?'Paused.':'';
  }
}

function paintStatus(){
  const el=document.getElementById('screenstate');
  if(!el)return;
  el.textContent=screenLine();
  el.className='screennote '+screenState();
  paintPlay();
}

// Asks for the screen, or asks for it again: the Device forgets what was
// asked for, and the next picture is the whole screen.
function screenAgain(){
  SCREEN_PACE=null;
  linkCall('screen.start',{fps:20,quality:60,...rdpSignIn()}).then(q=>screenSaid('screen.start',q),
    e=>{
      // Nobody is signed in to the RDP desktop yet: ask who to sign in as. A
      // sign-in that fails is said on the form, which stays.
      if(DEVICE&&DEVICE.protocol==='rdp'&&hostKeyRefused(e)){
        const sent=RDP.sent;RDP.sent=null;
        screenOff(false);
        return hostKeyAsk(e,key=>{RDP.retry={...sent,host_key:key};rdpConnect()},()=>rdpAsk(''));
      }
      if(DEVICE&&DEVICE.protocol==='rdp'&&(e.reason==='sign_in'||RDP.form))return rdpAsk(e.reason==='sign_in'?'':e.message);
      screenSaid('screen.stopped',{reason:e.message,final:!e.passing});
    });
}

// How many pictures are kept asked for ahead: a round trip's worth at 20 a
// second, and one more, between 2 and 30. Each that arrives is asked for again.
const screenAhead=()=>Math.min(30,Math.max(2,Math.ceil(SCREEN_RTT/1000*20)+1));
function screenAsk(){
  if(!inView())return;
  const p=SCREEN_PACE,n=p?screenAhead()-p.asks:0;
  if(n>0&&linkOpen()){p.asks+=n;linkSay('screen.ask',{n})}
}

// The whole screen in the next picture, for a canvas that lost what it had.
function screenFull(){
  if(SCREEN_PACE&&linkOpen())linkSay('screen.full',{});
}

function screenPing(){
  if(!linkOpen())return;
  const ping=SCREEN_PING={at:performance.now()};
  linkCall('channel.ping').then(q=>screenPong(ping,q));
}
function screenPong(ping,q){
  if(SCREEN_PING!==ping)return;
  // Sized by the network alone: the time a ping waited behind pictures would
  // ask for more pictures, which would make the next ping wait longer.
  SCREEN_RTT=Math.max(0,performance.now()-ping.at-Math.max(0,Number(q.answered)-Number(q.arrived)||0));SCREEN_PING=null;
  screenAsk();
}

// Asks for the screen on the channel: the Device answers that it started, and
// the pictures follow.
function screenStart(){
  if(!linkOpen()||SCREEN_ON)return;
  clearTimeout(SCREEN_RETRY);SCREEN_RETRY=null;
  SCREEN_ON=true;SCREEN_SEEN=0;SCREEN_FRAMES=0;SCREEN_FPS='';SCREEN_SECURE=false;
  SCREEN_LAST=Date.now();
  CAN_CONTROL=false;CONTROL_ASKED=false;SCREEN_WAITING=false;
  const wrap=document.getElementById('screenwrap');
  if(wrap)wrap.style.display='block';
  // Timed ahead of the start, which takes its own while in the same queue.
  screenPing();
  screenAgain();
  clearInterval(SCREEN_PINGS);
  SCREEN_PINGS=setInterval(screenPing,30000);
  // Pictures can stop without anything else happening: signing out takes the
  // desktop away and the Device spends half a minute finding the next one.
  clearInterval(SCREEN_WATCH);
  SCREEN_WATCH=setInterval(()=>{
    // A screen nobody is touching sends nothing, and that is not a fault: a
    // lock screen holding still would otherwise read as a stream in trouble.
    // Nor does one waiting for the person at the computer to allow it.
    if(!SCREEN_ON||SCREEN_SEEN||SCREEN_WAITING)return;
    // Started, and nothing has ever been drawn: that is not a slow desktop, it
    // is a screen that is not coming, and asking again is what fixes it.
    if(Date.now()-SCREEN_LAST>12000)screenGaveUp();
  },2000);
  // Counted against the clock rather than against arrivals.
  clearInterval(SCREEN_TICK);
  SCREEN_TICK=setInterval(()=>{
    SCREEN_FPS=Math.round(SCREEN_FRAMES)+' FPS';
    SCREEN_FRAMES=0;
    paintStatus();
  },1000);
  paintStatus();
}

// The screen stops here. tell asks the Device to stop sending it, which a
// channel that has gone, or a Device that stopped it first, does not need.
function screenOff(tell){
  // Before the Device is told, while it still takes keys.
  releaseHeld();
  if(tell&&SCREEN_ON&&linkOpen())linkSay('screen.stop',{});
  releaseControl();
  clearTimeout(SCREEN_RETRY);SCREEN_RETRY=null;
  clearInterval(SCREEN_WATCH);SCREEN_WATCH=null;
  clearInterval(SCREEN_TICK);SCREEN_TICK=null;
  clearInterval(SCREEN_PINGS);SCREEN_PINGS=null;SCREEN_PING=null;
  SCREEN_ON=false;SCREEN_SEEN=0;SCREEN_FPS='';SCREEN_SECURE=false;
  SCREEN_PACE=null;SCREEN_GAP=false;SCREEN_WAITING=false;CONTROL_ASKED=false;
  if(PIP)PIP.close();
  if(document.pictureInPictureElement)document.exitPictureInPicture().catch(()=>{});
  SCREEN_CANVAS=null;
  forgetScreens();
  zoomReset();
  paintPlay();
}

// A screen that stopped by itself -- the Device between desktops, its capture
// failing, nothing ever drawn -- is asked for again, sooner at first, then less
// often. The rest of the channel carries on meanwhile.
function screenGaveUp(){
  screenOff(true);
  if(!SCREEN_PAUSED)SCREEN_RETRY=setTimeout(()=>{SCREEN_RETRY=null;render()},backoff(SCREEN_TRIES++));
  paintStatus();
}

// One picture, drawn onto what is already there. Every picture that answers
// an ask is asked for again, drawn or not -- nowhere to draw it, one that did
// not decode -- once it is done with, so a page slow to draw is sent fewer.
// One that did not decode, or landed on nothing, asks for the whole screen.
// Pictures are decoded side by side but drawn in the order they came: a large
// whole picture still decoding must not land over newer tiles drawn after it.
let SCREEN_TURN=Promise.resolve();
async function screenPicture(bytes,turn){
  const pace=SCREEN_PACE;
  const done=()=>{
    if(pace&&pace===SCREEN_PACE){pace.asks=Math.max(0,pace.asks-1);screenAsk()}
  };
  if(!SCREEN_ON)return done();
  const canvas=screenCanvas();
  if(!canvas){SCREEN_GAP=true;return done()}
  if(SCREEN_GAP){SCREEN_GAP=false;screenFull()}
  try{
    const view=new DataView(bytes.buffer,bytes.byteOffset,bytes.byteLength);
    if(String.fromCharCode(bytes[0],bytes[1],bytes[2],bytes[3])===TILES){
      const w=view.getUint16(4),h=view.getUint16(6),count=view.getUint16(8);
      const pieces=[];
      let at=10;
      for(let i=0;i<count;i++){
        const x=view.getUint16(at),y=view.getUint16(at+2),len=view.getUint32(at+8);
        const body=bytes.subarray(at+12,at+12+len);
        at+=12+len;
        pieces.push(createImageBitmap(new Blob([body],{type:'image/jpeg'}))
          .then(bitmap=>({bitmap,x,y})));
      }
      const drawn=await Promise.all(pieces);
      await turn;
      // Tiles on a canvas just cleared leave the rest of it blank.
      if(resizeScreen(canvas,w,h))screenFull();
      const ctx=canvas.getContext('2d');
      for(const p of drawn){
        ctx.drawImage(p.bitmap,p.x,p.y);
        p.bitmap.close();
      }
    }else{
      const bitmap=await createImageBitmap(new Blob([bytes],{type:'image/jpeg'}));
      await turn;
      resizeScreen(canvas,bitmap.width,bitmap.height);
      canvas.getContext('2d').drawImage(bitmap,0,0);
      bitmap.close();
    }
  }catch(err){screenFull();return done()}
  done();
  SCREEN_FRAMES++;
  const first=!SCREEN_SEEN;
  SCREEN_LAST=Date.now();SCREEN_SEEN++;SCREEN_TRIES=0;
  if(first)paintStatus();
}

// What the Device says about the screen, and about the input and clipboard
// that go with it.
function screenSaid(method,q){
  switch(method){
    case 'screen.start':
      if(!SCREEN_ON)return;
      // Allowed after a wait at the computer: the wait for the first picture
      // starts now.
      if(SCREEN_WAITING){SCREEN_WAITING=false;SCREEN_LAST=Date.now()}
      // A start comes with one picture asked for; the rest are asked for now.
      SCREEN_PACE={asks:1};
      screenAsk();
      // Whether Control is given now. Where the Policy asks first, it is asked
      // for when Control is pressed (askControl).
      CAN_CONTROL=Boolean(devicePolicy(DEVICE).control!=='off'&&q.input);
      if(CAN_CONTROL)takeControl();
      // Asked as soon as the screen starts rather than when somebody presses the
      // button, because whether the button is there at all is the answer. A
      // page is one screen.
      if(!pageShown())askScreens();
      // Signed in: the desktop takes the form's place.
      if(RDP.form)RDP.form=false;
      // A remote desktop's Clear session is in the top bar once signed in to,
      // and only a render draws the bar.
      if(pageShown())return render();
      paintStatus();
      return;
    case 'screen.stopped':{
      if(!SCREEN_ON)return;
      SCREEN_WAITING=false;
      // Only a screen this Device switched off stays stopped until play is
      // pressed again. Anything else -- the person signing out, the desktop
      // changing, the capture failing -- is asked for again on its own.
      if(!q.final)return screenGaveUp();
      screenOff(false);SCREEN_PAUSED=true;
      SCREEN_STOP=String(q.reason||'Stopped.');
      // A page cleared opens again, new, as a browser does, and says nothing.
      if(DEVICE&&onPage(DEVICE.protocol)&&q.code==='cleared'){SCREEN_PAUSED=false;SCREEN_STOP='';return screenStart()}
      // Why it stopped, once, as the Device said it.
      toast(SCREEN_STOP);
      // An RDP desktop that ended needs a sign-in to open again.
      if(DEVICE&&DEVICE.protocol==='rdp')return rdpAsk();
      render();
      return;
    }
    case 'screen.secure':
      SCREEN_SECURE=Boolean(q.secure);
      paintStatus();
      return;
    case 'screen.control':
      // The answer to Control pressed: given, or why not. Watching goes on
      // either way.
      CONTROL_ASKED=false;SCREEN_WAITING=false;
      if(!SCREEN_ON)return;
      if(q.input){CAN_CONTROL=true;takeControl()}
      else toast(String(q.reason||''));
      paintStatus();paintControl();
      return;
    case 'channel.size':{
      // The Device changed what it is capturing.
      const canvas=SCREEN_ON&&screenCanvas();
      if(canvas&&q.width>0&&q.height>0){
        resizeScreen(canvas,q.width,q.height);
        canvas.getContext('2d').clearRect(0,0,q.width,q.height);
      }
      return;
    }
    case 'channel.status':
      if(q.note)toast(q.note);
      return;
    case 'clipboard':
      if(q.written)return pasteLanded();
      // The lock screen takes no paste, so the Device typed it instead.
      if(q.typed){PASTING=false;return}
      if(q.reason)PASTING=false;
      // A clipboard that came back empty or refused is a toast: nothing about
      // it stops the session.
      const toBox=COPY_TO_BOX;COPY_TO_BOX=false;
      if(q.reason)toast(q.reason);
      else if(toBox){const box=document.getElementById('toolstext');if(box)box.value=q.text||''}
      else if(q.text)tookClipboard(q.text);
      return;
    case 'channel.input.refused':
      if(!SCREEN_ON)return;
      CAN_CONTROL=false;
      releaseControl();
      paintStatus();
      return;
  }
}

let CONTROL=false,LAST_MOVE=0,CAN_CONTROL=false;

// Where the picture actually is on the page.
function screenBox(){
  const img=SCREEN_CANVAS;
  if(!img||!img.width||!img.height)return null;
  const box=img.getBoundingClientRect();
  if(!box.width||!box.height)return null;
  const scale=Math.min(box.width/img.width,box.height/img.height);
  const w=img.width*scale,h=img.height*scale;
  return {left:box.left+(box.width-w)/2,top:box.top+(box.height-h)/2,w,h};
}

function screenPoint(e){
  const box=screenBox();
  if(!box)return null;
  const x=(e.clientX-box.left)/box.w,y=(e.clientY-box.top)/box.h;
  if(x<0||x>1||y<0||y>1)return null;
  return {x,y};
}

function sendInput(events){
  if(!CONTROL||!screensReady()||!events.length)return;
  linkSay('channel.input',{events});
}

const onScreen=e=>CONTROL&&e.target&&e.target.id==='screenimg';

// Whether the pointer is over the picture, kept from the moves that are being
// watched anyway.
let OVER_SCREEN=false;

const onScreenMove=e=>{
  OVER_SCREEN=Boolean(e.target&&e.target.id==='screenimg');
  if(!onScreen(e))return;
  const at=screenPoint(e);if(!at)return;
  const now=Date.now();
  if(now-LAST_MOVE<40)return;
  LAST_MOVE=now;
  sendInput([{type:'move',x:at.x,y:at.y}]);
};
// The wire calls these what the Device calls them (4.wire-protocol.md): a
// named type, a named button, a key by name.
const BUTTONS=['left','middle','right'];
const onScreenButton=e=>{
  // A click's Shift is let go even when the button comes up off the picture.
  if(!onScreen(e)){if(e.type==='mouseup'&&LENT_MODS.size)sendInput(modsLent());return}
  const at=screenPoint(e);if(!at)return;
  e.preventDefault();
  // The default is cancelled so the page does not select or drag, and that also
  // cancels the browser moving focus off the Chat box.
  if(e.type==='mousedown'){
    const had=document.activeElement;
    if(had&&had!==document.body&&had.id!=='screenkeys'&&had.blur)had.blur();
  }
  // Shift, Ctrl and Alt held for a click are pressed with the button and let
  // go with it, as a key's are, so Shift+click and Ctrl+click reach the Device.
  const button={type:e.type==='mousedown'?'mouse_down':'mouse_up',
    x:at.x,y:at.y,button:BUTTONS[e.button]||'left'};
  if(e.type==='mousedown')sendInput([...modsPressed(e),button]);
  else sendInput([button,...modsLent()]);
};
const onScreenWheel=e=>{
  if(!onScreen(e))return;
  const at=screenPoint(e);if(!at)return;
  e.preventDefault();
  sendInput([{type:'scroll',x:at.x,y:at.y,notch:-e.deltaY/100}]);
};
const onScreenMenu=e=>{if(onScreen(e))e.preventDefault()};

// ---- touch ----
const COARSE=(()=>{try{return matchMedia('(pointer:coarse)').matches}catch(e){return false}})();
let TOUCH_DIRECT=(()=>{try{return localStorage.getItem('vs.touch')==='direct'}catch(e){return false}})();
let VX=0.5,VY=0.5,TOUCH=null,TOUCH_MOVE=0;
// The trackpad taps as a touchpad does. A finger lifted within TAP_MAX without
// moving is a tap: the button goes down as it lifts and comes up TAP_AGAIN
// later. A finger landing again inside that moment keeps the button down, so
// moving then drags and lifting quickly is the second click of a double click.
// A finger only resting is nothing, and holding one still never drags. The
// timings are a touchpad's (libinput taps within 180 ms and drags within 300),
// lengthened a little for glass, which is tapped more slowly.
const TAP_MAX=300,TAP_AGAIN=250;
// The release a trackpad tap is waiting to send.
let TAPPED=null;
function tapRelease(){
  if(!TAPPED)return;
  clearTimeout(TAPPED);TAPPED=null;
  sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}]);
}
// How far a finger may travel and still count as held on one spot. Small, so a
// move responds almost at once, but past a stray touch or hand tremor.
const MOVE_SLOP=10;
// Direct is a mouse under the finger: the button goes down this long after the
// finger lands, or at once if it moves, and comes up when it lifts. The pause is
// for a second finger, which makes the touch a scroll, a pinch or a right-click
// instead of a press.
const DIRECT_PRESS=120;

function touchMode(){
  TOUCH_DIRECT=!TOUCH_DIRECT;
  try{localStorage.setItem('vs.touch',TOUCH_DIRECT?'direct':'pad')}catch(e){}
  render();
}

// A whole desktop on a phone is a postage stamp, so the picture zooms: pinch to
// magnify, and the view walks after the cursor rather than asking anybody to
// pan it by hand.
let ZOOM=1,TX=0,TY=0;

function paintZoom(){
  const img=document.getElementById('screenimg');
  if(!img)return;
  img.style.transformOrigin='center';
  img.style.transform=ZOOM===1&&!TX&&!TY?'':`translate(${TX}px,${TY}px) scale(${ZOOM})`;
}
function zoomReset(){ZOOM=1;TX=0;TY=0;paintZoom();paintCursor()}

// The button.
const ZOOM_STEPS=[1,2,4,8];
function zoomStep(){
  const at=ZOOM_STEPS.findIndex(z=>Math.abs(z-ZOOM)<0.05);
  const next=ZOOM_STEPS[(at<0?0:at+1)%ZOOM_STEPS.length];
  ZOOM=next;
  if(ZOOM===1){TX=0;TY=0}
  paintZoom();
  centreOnCursor();
  paintCursor();
}

// Magnified, the middle of the window is wherever the cursor is: the finger
// moved it there, and the point of magnifying was to see what it is on.
function centreOnCursor(){
  const wrap=document.getElementById('screenwrap');
  const box=screenBox();
  if(!wrap||!box||ZOOM<=1){panBy(0,0);return}
  const r=wrap.getBoundingClientRect();
  panBy((r.left+r.width/2)-(box.left+VX*box.w),
        (r.top+r.height/2)-(box.top+VY*box.h));
}
// The picture may not be pulled off the middle further than it has room for:
// past that there is black on one side and desktop off the other.
function panBy(dx,dy){
  const wrap=document.getElementById('screenwrap'),img=document.getElementById('screenimg');
  if(!wrap||!img)return;
  const r=wrap.getBoundingClientRect();
  const fit=Math.min(r.width/img.width,r.height/img.height);
  const w=img.width*fit*ZOOM,h=img.height*fit*ZOOM;
  const maxX=Math.max(0,(w-r.width)/2),maxY=Math.max(0,(h-r.height)/2);
  TX=Math.min(maxX,Math.max(-maxX,TX+dx));
  TY=Math.min(maxY,Math.max(-maxY,TY+dy));
  paintZoom();
}
function zoomBy(factor){
  const was=ZOOM;
  ZOOM=Math.min(ZOOM_STEPS[ZOOM_STEPS.length-1],Math.max(1,ZOOM*factor));
  if(ZOOM===was)return;
  if(ZOOM===1){TX=0;TY=0}
  paintZoom();
  panBy(0,0);
  followCursor();
  paintCursor();
}
// Zoomed in, the cursor is what the view is for: keep it off the edges.
function followCursor(){
  const wrap=document.getElementById('screenwrap');
  const box=screenBox();
  if(!wrap||!box||ZOOM<=1)return;
  const r=wrap.getBoundingClientRect(),margin=56;
  const cx=box.left+VX*box.w,cy=box.top+VY*box.h;
  let dx=0,dy=0;
  if(cx<r.left+margin)dx=r.left+margin-cx;
  else if(cx>r.right-margin)dx=r.right-margin-cx;
  if(cy<r.top+margin)dy=r.top+margin-cy;
  else if(cy>r.bottom-margin)dy=r.bottom-margin-cy;
  if(dx||dy){panBy(dx,dy);paintCursor()}
}

function paintCursor(){
  const dot=document.getElementById('screencursor');
  if(!dot)return;
  const box=screenBox();
  if(!box||!COARSE||TOUCH_DIRECT||!CONTROL){dot.hidden=true;return}
  dot.hidden=false;
  // Filled while the button is down.
  dot.classList.toggle('down',Boolean(TOUCH&&TOUCH.down));
  dot.style.left=(box.left+VX*box.w)+'px';
  dot.style.top=(box.top+VY*box.h)+'px';
}

function cursorTo(x,y){
  VX=Math.min(1,Math.max(0,x));
  VY=Math.min(1,Math.max(0,y));
  paintCursor();
}

// Sent at the same rate as a mouse: the Device draws frames, not a pointer
// track, and every extra move is a frame of somebody else's bandwidth.
function cursorMoved(){
  const now=Date.now();
  if(now-TOUCH_MOVE<40)return;
  TOUCH_MOVE=now;
  sendInput([{type:'move',x:VX,y:VY}]);
}

const buzz=ms=>{try{navigator.vibrate&&navigator.vibrate(ms)}catch(e){}};
const clickAt=button=>sendInput([
  {type:'move',x:VX,y:VY},
  {type:'mouse_down',x:VX,y:VY,button},
  {type:'mouse_up',x:VX,y:VY,button}]);

// A phone shows its keyboard for a focused field and for nothing else, so there
// is a field: off the edge of the screen, emptied as fast as it fills, and
// never read for anything but what to type on the Device.
// The field is not empty.
// Non-breaking spaces, named by code point rather than written out: nothing a
// person can type is mistaken for padding, no keyboard trims it, and the source
// says which space it is instead of holding an invisible byte.
const SOFT_PAD=String.fromCharCode(160).repeat(64);
function softArm(box){
  box.value=SOFT_PAD;
  try{box.setSelectionRange(SOFT_PAD.length,SOFT_PAD.length)}catch(e){}
}
function screenKeyboard(){
  const box=document.getElementById('screenkeys');
  if(!box)return;
  softArm(box);
  box.focus();
}
// How much of the padding is still there.
function softKept(v){
  const most=Math.min(v.length,SOFT_PAD.length);
  let i=0;
  while(i<most&&v.charCodeAt(i)===0xa0)i++;
  return i;
}
function softText(box){
  const v=box.value;
  const kept=softKept(v);
  const gone=SOFT_PAD.length-kept, typed=v.slice(kept);
  softArm(box);
  if(!CONTROL)return;
  if(gone>0)sendInput(Array.from({length:gone},()=>({type:'key',key:'backspace'})));
  if(typed)typeOut(typed);
}

// Backspace is not in here: it is read off the field above, which is the only
// way to hear a held one.
const SOFT_KEYS={Enter:'enter',Tab:'tab',Escape:'escape',
  ArrowUp:'up',ArrowDown:'down',ArrowLeft:'left',ArrowRight:'right'};
function softKey(e){
  if(!CONTROL)return;
  const named=SOFT_KEYS[e.key];
  if(!named)return;
  e.preventDefault();
  sendInput([{type:'key',key:named}]);
}

// Whatever else happens, the Device does not keep holding the button.
function releaseHeld(){
  // A modifier left down on the Device would change every key after it.
  if(HELD_MODS.size){
    sendInput([...HELD_MODS].map(key=>({type:'key_up',key})));
    HELD_MODS.clear();LENT_MODS.clear();
  }
  tapRelease();
  const was=TOUCH;
  TOUCH=null;
  if(!was)return;
  if(was.hold)clearTimeout(was.hold);
  if(was.down)sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}]);
  paintCursor();
}

// Direct's finger has become a press: the button goes down where the cursor
// already is, so it never jumps, and stays down until the finger lifts.
function takePress(){
  if(!TOUCH||TOUCH.down)return;
  if(TOUCH.hold){clearTimeout(TOUCH.hold);TOUCH.hold=null}
  TOUCH.down=true;
  sendInput([{type:'move',x:VX,y:VY},{type:'mouse_down',x:VX,y:VY,button:'left'}]);
  paintCursor();
}

// Where the fingers are: one finger's point, or the middle of two. Measured
// afresh whenever one comes or goes, which moves the middle without anybody
// having moved.
const touchCentre=list=>{let x=0,y=0;for(const t of list){x+=t.clientX;y+=t.clientY}return{x:x/list.length,y:y/list.length}};
function touchRebase(t,list){const c=touchCentre(list);t.x=c.x;t.y=c.y;t.count=list.length;t.gap=0}
// A two-finger tap is quick: two fingers rested and lifted are not one.
const TAP_TWO=350;

const onTouchStart=e=>{
  if(!CONTROL||!e.target||e.target.id!=='screenimg')return;
  e.preventDefault();
  const touch=e.touches[0];
  // A second finger on a tap's held button, before anything was dragged, makes
  // this two fingers after all: the tap is let go first.
  if(TOUCH&&TOUCH.again&&!TOUCH.moved&&e.touches.length>1){
    sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}]);
    TOUCH=null;
  }
  // A finger landing while the button is held does not start a new gesture,
  // and nor does one landing in a two-finger gesture: a scroll or a pinch
  // stays one, whatever its fingers do, until every one of them is up.
  if(TOUCH&&(TOUCH.down||TOUCH.most>1)){
    TOUCH.most=Math.max(TOUCH.most,e.touches.length);
    touchRebase(TOUCH,e.touches);
    return;
  }
  if(TOUCH&&TOUCH.hold)clearTimeout(TOUCH.hold);
  // One finger back inside a tap's moment keeps its button down; anything
  // else lets it go.
  const again=Boolean(TAPPED)&&!TOUCH_DIRECT&&e.touches.length===1;
  if(again){clearTimeout(TAPPED);TAPPED=null}
  else tapRelease();
  const centre=touchCentre(e.touches);
  TOUCH={
    fingers:e.touches.length,most:e.touches.length,moved:false,
    x:centre.x,y:centre.y,count:e.touches.length,at:Date.now(),
    // Where the finger landed, kept apart from where it is now.
    ox:touch.clientX,oy:touch.clientY,
    scrolled:0,down:again,again,hold:null,
  };
  if(TOUCH_DIRECT){
    const at=screenPoint(touch);
    if(at)cursorTo(at.x,at.y);
    if(e.touches.length===1)TOUCH.hold=setTimeout(takePress,DIRECT_PRESS);
  }
};

const onTouchMove=e=>{
  if(!TOUCH||!CONTROL)return;
  e.preventDefault();
  const touch=e.touches[0];
  if(!touch)return;
  TOUCH.most=Math.max(TOUCH.most,e.touches.length);
  if(e.touches.length!==TOUCH.count){touchRebase(TOUCH,e.touches);return}
  const centre=touchCentre(e.touches);
  const dx=centre.x-TOUCH.x,dy=centre.y-TOUCH.y;
  TOUCH.x=centre.x;TOUCH.y=centre.y;
  // Measured from where the finger landed.
  const far=Math.hypot(touch.clientX-TOUCH.ox,touch.clientY-TOUCH.oy);
  if(e.touches.length>1){
    // Two fingers do one of two things, and which one is settled by whether
    // they are moving apart: a pinch magnifies the picture here, and two
    // fingers travelling together turn the wheel on the Device.
    const gap=Math.hypot(e.touches[0].clientX-e.touches[1].clientX,
      e.touches[0].clientY-e.touches[1].clientY);
    if(!TOUCH.gap){TOUCH.gap=gap;return}
    if(!TOUCH.wheeling&&(TOUCH.pinching||Math.abs(gap-TOUCH.gap)>24)){
      TOUCH.pinching=true;
      zoomBy(gap/TOUCH.gap);
      TOUCH.gap=gap;
      return;
    }
    // Two fingers that have hardly moved are still a tap: a hand is never
    // perfectly still.
    TOUCH.travel=(TOUCH.travel||0)+Math.abs(dy);
    if(!TOUCH.wheeling&&TOUCH.travel<=MOVE_SLOP)return;
    TOUCH.wheeling=true;
    // A notch every quarter-inch or so, which is about what a trackpad gives
    // for the same movement.
    TOUCH.scrolled+=dy;
    while(Math.abs(TOUCH.scrolled)>=28){
      const notch=TOUCH.scrolled>0?1:-1;
      TOUCH.scrolled-=notch*28;
      sendInput([{type:'scroll',x:VX,y:VY,notch}]);
    }
    return;
  }
  // The finger left after two lift unevenly moves nothing: the gesture was
  // theirs.
  if(TOUCH.most>1&&!TOUCH.down)return;
  if(TOUCH_DIRECT){
    // Moving before the button went down puts it down where the finger landed,
    // so this is a drag from there; a tremor before then moves nothing.
    if(!TOUCH.down){
      if(far<=MOVE_SLOP)return;
      takePress();
    }
    const at=screenPoint(touch);
    if(at){cursorTo(at.x,at.y);cursorMoved()}
    return;
  }
  // A hair of travel is a tap still, or the second tap of a double click; real
  // travel is a move, or with a tap's button held, a drag.
  if(!TOUCH.moved){
    if(far<=MOVE_SLOP)return;
    TOUCH.moved=true;
  }
  pushCursor(dx,dy);
  cursorMoved();
};

// The cursor pushed by a finger's travel.
function pushCursor(dx,dy){
  const img=document.getElementById('screenimg');
  if(!img||!img.width)return;
  const speed=Math.min(2.6,Math.max(1,Math.hypot(dx,dy)/7));
  const gain=2*speed/ZOOM;
  cursorTo(VX+dx*gain/img.width,VY+dy*gain/img.height);
  followCursor();
}

const onTouchEnd=e=>{
  if(!TOUCH||!CONTROL)return;
  e.preventDefault();
  // Still a finger down: not over yet.
  if(e.touches.length){touchRebase(TOUCH,e.touches);return}
  const was=TOUCH;
  TOUCH=null;
  if(was.hold)clearTimeout(was.hold);
  const quick=Date.now()-was.at<=(was.most>1?TAP_TWO:TAP_MAX);
  // The second touch of a tap: lifted quickly where it landed, the second
  // click of a double click; otherwise the end of a drag.
  if(was.again&&!was.moved&&quick){
    sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'},
      {type:'mouse_down',x:VX,y:VY,button:'left'},{type:'mouse_up',x:VX,y:VY,button:'left'}]);
    buzz(8);
    paintCursor();
    return;
  }
  if(was.down){
    sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}]);
    paintCursor();
    return;
  }
  // A move was done as it went, and two fingers that scrolled or pinched were
  // doing that; a finger or two only resting is nothing.
  if(was.moved||was.wheeling||was.pinching||!quick)return;
  if(was.most>1){clickAt('right');buzz(18);return}
  // Direct clicks where it is tapped. The trackpad presses as the finger lifts
  // and lets go a moment later, unless a finger comes back for a drag or a
  // double click.
  if(TOUCH_DIRECT){clickAt('left');buzz(8);return}
  sendInput([{type:'move',x:VX,y:VY},{type:'mouse_down',x:VX,y:VY,button:'left'}]);
  TAPPED=setTimeout(()=>{TAPPED=null;sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}])},TAP_AGAIN);
  buzz(8);
};

// A touch the system takes back -- a gesture of its own, an alert over the page
// -- did nothing: what it held is let go, and nothing is clicked.
const onTouchCancel=()=>{
  const was=TOUCH;
  TOUCH=null;
  if(!was)return;
  if(was.hold)clearTimeout(was.hold);
  if(was.down)sendInput([{type:'mouse_up',x:VX,y:VY,button:'left'}]);
  paintCursor();
};

document.addEventListener('mousemove',onScreenMove);
document.addEventListener('mousedown',onScreenButton);
document.addEventListener('mouseup',onScreenButton);
document.addEventListener('wheel',onScreenWheel,{passive:false});
document.addEventListener('contextmenu',onScreenMenu);
// A dialog over the screen owns the keyboard and the clipboard while it is up.
const screenBlocked=()=>Boolean(document.querySelector('dialog[open]'));
// A browser hands the text over with this event and asks nobody's permission,
// so it is the paste that works even where reading the clipboard by script is
// refused.
document.addEventListener('paste',e=>{
  if(!CONTROL||screenBlocked()||!OVER_SCREEN)return;
  if(typingHere(document.activeElement))return;
  const text=e.clipboardData&&e.clipboardData.getData('text');
  if(!text)return;
  e.preventDefault();
  pasteToScreen(text);
});
// Ctrl and the wheel, and a two-finger pinch on a laptop trackpad, are how a
// desktop browser zooms the page.
document.addEventListener('wheel',e=>{if(e.ctrlKey)e.preventDefault()},{passive:false});
for(const name of ['gesturestart','gesturechange','gestureend'])
  document.addEventListener(name,e=>e.preventDefault());
// A call arriving, the app being swiped away, the screen locking: the touch
// never ends, so the release has to come from somewhere else. Shown again, the
// canvas may be blank: a phone's browser drops it while hidden.
// Hidden, the page asks for no pictures; shown again, it asks for the whole
// screen.
document.addEventListener('visibilitychange',()=>{if(document.hidden)releaseHeld();else{screenFull();screenAsk()}});
document.addEventListener('touchstart',onTouchStart,{passive:false});
document.addEventListener('touchmove',onTouchMove,{passive:false});
document.addEventListener('touchend',onTouchEnd,{passive:false});
document.addEventListener('touchcancel',onTouchCancel,{passive:false});
// Where the keyboard goes is decided by what was last pressed on, not by focus.
let KEYS_ON_SCREEN=false;
document.addEventListener('pointerdown',e=>{
  KEYS_ON_SCREEN=Boolean(e.target&&e.target.id==='screenimg');
},true);
function typingHere(into){
  if(!into||!(/^(INPUT|TEXTAREA|SELECT)$/.test(into.tagName)||into.isContentEditable))return false;
  // The phone keyboard's own field speaks for itself, through softText.
  return into.id==='screenkeys'||!KEYS_ON_SCREEN;
}

const onScreenKey=e=>{
  if(screenBlocked())return;
  if(e.type==='keydown'&&e.ctrlKey&&e.altKey&&e.key==='Escape'){
    e.preventDefault();releaseControl();return;
  }
  // Somebody typing into this page is not typing on the Device.
  if(typingHere(e.target))return;
  // Ctrl+V is not passed on -- sending the chord would paste the Device's
  // clipboard, which is not the one the person just copied from -- and it is
  // not answered here either.
  if((e.ctrlKey||e.metaKey)&&(e.key==='v'||e.key==='V'))return;
  // Ctrl+C goes to the Device untouched -- copying happens there, on whatever
  // is selected there -- and then this asks for what it put on its clipboard,
  // so the text lands in the clipboard of whoever pressed the keys.
  if((e.ctrlKey||e.metaKey)&&(e.key==='c'||e.key==='C')){
    if(!OVER_SCREEN)return;
    if(e.type==='keydown'){
      clearTimeout(COPY_ASK);
      COPY_ASK=setTimeout(copyFromScreen,350);
    }
  }
  e.preventDefault();
  // A modifier on its own is not forwarded. The modifiers a chord needs are
  // synthesized from the event's flags around the key and released with it, so
  // none is ever left held -- a Shift left down was turning every '-' into '_'.
  if(MOD_KEYS.has(e.key))return;
  // A plain printable character is sent as text, by its exact keysym, which
  // already carries its case and level. No separate Shift is sent for it, so
  // there is nothing to leak; capitals and symbols come out right on their own.
  if([...e.key].length===1&&!e.ctrlKey&&!e.altKey&&!e.metaKey){
    if(e.type==='keydown')sendInput([{type:'type',text:e.key}]);
    return;
  }
  const name=keyNamed(e);
  if(!name)return;
  const key={type:e.type==='keydown'?'key_down':'key_up',key:name};
  if(e.type==='keydown')return sendInput([...modsFor(e,name),key]);
  modsFor(e,name);   // a modifier's own release is noted; others return nothing
  sendInput([key,...modsLent()]);
};

// Which of Ctrl, Alt and Shift the Device is holding, kept in step with what
// every key event says is held.
const HELD_MODS=new Set();
// The ones pressed here on a key's behalf rather than by their own key: they
// are let go with that key, since no release of their own is coming.
const LENT_MODS=new Set();
function modsFor(e,name){
  if(['ctrl','alt','shift'].includes(name)){
    if(e.type==='keydown')HELD_MODS.add(name);else HELD_MODS.delete(name);
    LENT_MODS.delete(name);
    return [];
  }
  return e.type==='keydown'?modsPressed(e):[];
}
// Presses what the event says is held and the Device is not, and lets go what
// it is holding that the event says is not.
function modsPressed(e){
  const out=[];
  for(const [flag,mod] of [['ctrlKey','ctrl'],['altKey','alt'],['shiftKey','shift']]){
    if(e[flag]&&!HELD_MODS.has(mod)){HELD_MODS.add(mod);LENT_MODS.add(mod);out.push({type:'key_down',key:mod})}
    else if(!e[flag]&&HELD_MODS.has(mod)){HELD_MODS.delete(mod);LENT_MODS.delete(mod);out.push({type:'key_up',key:mod})}
  }
  return out;
}
function modsLent(){
  const out=[...LENT_MODS].map(key=>({type:'key_up',key}));
  for(const m of LENT_MODS)HELD_MODS.delete(m);
  LENT_MODS.clear();
  return out;
}

// A browser says "Escape", " ", "ArrowUp", "Control"; a Device is asked for
// "escape", "space", "up", "ctrl".
// Modifier keys, which are not forwarded on their own - a chord's modifiers are
// taken from the flags on the key event itself.
const MOD_KEYS=new Set(['Shift','Control','Alt','Meta','OS','AltGraph','CapsLock']);
const KEY_NAMES={' ':'space',Escape:'escape',Enter:'enter',Tab:'tab',
  Backspace:'backspace',Delete:'delete',Insert:'insert',Home:'home',End:'end',
  PageUp:'pageup',PageDown:'pagedown',ArrowUp:'up',ArrowDown:'down',
  ArrowLeft:'left',ArrowRight:'right',Control:'ctrl',Alt:'alt',Shift:'shift',
  Meta:'win',OS:'win',CapsLock:'capslock',PrintScreen:'printscreen',
  ContextMenu:'menu'};
function keyNamed(e){
  const k=e.key;
  if(KEY_NAMES[k])return KEY_NAMES[k];
  if(/^F\d{1,2}$/.test(k))return k.toLowerCase();
  if([...k].length===1)return k.toLowerCase();
  return '';
}

function toggleControl(){
  if(CONTROL)return releaseControl();
  if(CAN_CONTROL)return takeControl();
  askControl();
}

// Control pressed before it is given: the Device is asked for it, and asks the
// person at the computer where the Policy says to.
let CONTROL_ASKED=false;
function askControl(){
  if(!SCREEN_ON||!linkOpen()||CONTROL_ASKED||devicePolicy(DEVICE).control==='off')return;
  CONTROL_ASKED=true;
  linkCall('screen.control').then(q=>screenSaid('screen.control',q),e=>screenSaid('screen.control',{reason:e.message}));
  paintStatus();
}

function takeControl(){
  if(!SCREEN_ON)return;
  CONTROL=true;
  const img=document.getElementById('screenimg');
  if(img)img.style.cursor='default';
  window.addEventListener('keydown',onScreenKey,true);
  window.addEventListener('keyup',onScreenKey,true);
  paintCursor();paintControl();
}

function releaseControl(){
  if(!CONTROL)return;
  CONTROL=false;
  const img=document.getElementById('screenimg');
  if(img)img.style.cursor='';
  window.removeEventListener('keydown',onScreenKey,true);
  window.removeEventListener('keyup',onScreenKey,true);
  TOUCH=null;
  paintCursor();paintControl();
}
// The Control button follows whether input is held, which a stream opening or
// closing changes without a render.
function paintControl(){
  const el=document.getElementById('ctrlbtn');
  if(!el)return;
  el.classList.toggle('p',CONTROL);
  el.setAttribute('aria-pressed',String(CONTROL));
}

// The drawn cursor is placed in page coordinates, so anything that moves the
// picture -- a turned phone, a resized window, a keyboard sliding up -- moves
// it.
window.addEventListener('resize',paintCursor);
// The top bar's menu on a phone closes at a press anywhere outside it.
document.addEventListener('pointerdown',e=>{
  const open=document.querySelector('.acctools.open');
  if(open&&!open.contains(e.target)&&!e.target.closest('.acctoolsbtn'))open.classList.remove('open');
});

// The channel's heartbeat, to the Device only: a still screen sends nothing,
// and the Device closes a channel its client has said nothing on for ten
// minutes. Said only while the page is in view or its sound is on: a page left hidden
// and silent goes quiet, and the Device closes its channel as Idle -- and with
// the last channel, what the session was allowed. It goes through the app server
// even when the direct path is up, so the socket there is never idle long
// enough for a proxy in front of the app server to close it.
setInterval(()=>{if(linkOpen()&&(inView()||SOUND_ON))linkPut(false,FRAME_MESSAGE,
  linkMessage({method:'channel.heartbeat'}),true)},60000);
window.addEventListener('orientationchange',paintCursor);

start();
