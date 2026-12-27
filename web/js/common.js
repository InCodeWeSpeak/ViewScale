const COPY='<svg viewBox="0 0 24 24"><rect x="9" y="9" width="12" height="12" rx="2"/>'
  +'<path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>';

// The copy button belongs to the .code component, not to every place that
// writes one.
function copyable(root=document){
  root.querySelectorAll('.code').forEach(el=>{
    if(el.tagName==='INPUT'||el.querySelector('.copy'))return;
    el.insertAdjacentHTML('beforeend',
      `<button class="btn icon copy" type="button" aria-label="Copy">${COPY}</button>`);
  });
}
document.addEventListener('DOMContentLoaded',()=>copyable());

// A press that starts and ends outside an open dialog closes it, the way Escape
// does. One that starts inside -- selecting text, dragging -- and is let go
// outside leaves it open.
const outsideOf=(dlg,e)=>{
  if(!dlg||dlg.tagName!=='DIALOG'||!dlg.open)return false;
  const r=dlg.getBoundingClientRect();
  return e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom;
};
let PRESSED_OUTSIDE=null;
document.addEventListener('pointerdown',e=>{PRESSED_OUTSIDE=outsideOf(e.target,e)?e.target:null},true);
document.addEventListener('pointerup',e=>{
  const dlg=PRESSED_OUTSIDE;PRESSED_OUTSIDE=null;
  if(dlg&&e.target===dlg&&outsideOf(dlg,e))dlg.dispatchEvent(new Event('cancel',{cancelable:true}));
},true);

// Caught on the way down and stopped there, so a copy button inside a row that
// opens something copies and does nothing else. What it copies is what the box
// shows, or its data-copy where the box shows less than what is copied. One
// with a click of its own -- the join page's, which says whether it copied --
// is left to it.
document.addEventListener('click',e=>{
  const c=e.target.closest('.code .copy');
  if(!c||c.onclick)return;
  e.stopPropagation();
  const held=c.closest('.code');
  const box=held.cloneNode(true);
  box.querySelector('.copy').remove();
  navigator.clipboard.writeText(held.dataset.copy??box.textContent.trim());
  c.classList.add('done');
  setTimeout(()=>c.classList.remove('done'),1200);
},true);

document.addEventListener('click',e=>{
  const th=e.target.closest('th.sort');
  if(!th)return;
  const head=th.parentNode,body=th.closest('table').tBodies[0],
        i=[...head.children].indexOf(th),
        asc=th.classList.contains('on')&&!th.classList.contains('asc');
  [...head.children].forEach(h=>h.classList.remove('on','asc'));
  th.classList.add('on'); if(asc)th.classList.add('asc');
  [...body.rows].sort((a,b)=>(asc?1:-1)*b.cells[i].innerText
    .localeCompare(a.cells[i].innerText,undefined,{numeric:true}))
    .forEach(r=>body.appendChild(r));
});

// The nav follows the breakpoint rather than being decided once at load: a
// window that starts narrow and is widened would otherwise keep the drawer
// state it booted with.
const wide=matchMedia('(min-width:768px)');
const syncNav=()=>document.documentElement.classList.toggle('shownav',wide.matches);
syncNav(); wide.addEventListener('change',syncNav);

function setNav(on){
  document.documentElement.classList.toggle('shownav',on);
  document.querySelectorAll('.burger').forEach(b=>{
    b.setAttribute('aria-expanded',on);
    b.ariaLabel=on?'Hide the menu':'Show the menu';
  });
}
document.addEventListener('click',e=>{
  const hit=e.target.closest('.burger,.drawer');
  if(hit)setNav(hit.classList.contains('drawer')?false:!document.documentElement.classList.contains('shownav'));
});
// On a phone the menu is a drawer over the page, so going anywhere from it
// puts it away. Beside the page, it stays until it is toggled. A button that
// folds a group of it is not going anywhere, and a page with places of its own
// opens them in the drawer, where picking one puts it away. Read before the
// click is handled, since handling it may draw the menu again without the
// element clicked.
document.addEventListener('click',e=>{
  if(!wide.matches&&e.target.closest('aside a:not([data-sided]),aside button:not([aria-expanded])'))setNav(false);
},true);
document.addEventListener('change',e=>{
  if(!wide.matches&&e.target.closest('aside select'))setNav(false);
});

document.addEventListener('click',e=>{
  const t=e.target.closest('[data-open]');
  if(t)document.getElementById(t.dataset.open).showModal();
});

async function hold(el,fn){
  let r;
  try{r=fn()}catch(e){console.error(e);return}
  if(!r||typeof r.then!=='function')return r;
  const html=el.innerHTML,w=el.offsetWidth;
  el.setAttribute('aria-busy','true');
  el.style.minWidth=w+'px';
  el.innerHTML='<span class="spin"></span>';
  try{return await r}
  finally{if(el.isConnected){el.removeAttribute('aria-busy');
    el.style.minWidth='';el.innerHTML=html}}
}

function busy(on){
  const b=document.querySelector('.bar');
  if(b)b.classList.toggle('on',on);
}

// ---- the app ----

const I={
 devices:'<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>',
 approvals:'<svg viewBox="0 0 24 24"><path d="M20 6 9 17l-5-5"/></svg>',
 warn:'<svg viewBox="0 0 24 24"><path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"/><path d="M12 9v4M12 17h.01"/></svg>',
 sessions:'<svg viewBox="0 0 24 24"><path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1 1"/><path d="M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1-1"/></svg>',
 audit:'<svg viewBox="0 0 24 24"><path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/></svg>',
 web:'<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>',
 clear:'<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4M14.5 7.5l-5 5M9.5 7.5l5 5"/></svg>',
 invite:'<svg viewBox="0 0 24 24"><path d="M15 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="8.5" cy="7" r="4"/><path d="M19 8v6M16 11h6"/></svg>',
 members:'<svg viewBox="0 0 24 24"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M23 21v-2a4 4 0 0 0-3-3.9M16 3.1a4 4 0 0 1 0 7.8"/></svg>',
 screen:'<svg viewBox="0 0 24 24"><rect x="2.5" y="4" width="19" height="13" rx="2"/><path d="M9 21h6M12 17v4"/></svg>',
 newtab:'<svg viewBox="0 0 24 24"><path d="M14 4h6v6M20 4l-8.5 8.5"/><path d="M18 14v4.5A1.5 1.5 0 0 1 16.5 20h-11A1.5 1.5 0 0 1 4 18.5v-11A1.5 1.5 0 0 1 5.5 6H10"/></svg>',
  instructions:'<svg viewBox="0 0 24 24"><path d="M6 3h9l4 4v14H6z"/><path d="M9 11h7M9 15h7"/></svg>',
 policy:'<svg viewBox="0 0 24 24"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/></svg>',
 segments:'<svg viewBox="0 0 24 24"><path d="M12 2 3 7l9 5 9-5z"/><path d="M3 12l9 5 9-5M3 17l9 5 9-5"/></svg>',
 folder:'<svg viewBox="0 0 24 24"><path d="M3 7a2 2 0 0 1 2-2h4l2 2.5h8a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
 file:'<svg viewBox="0 0 24 24"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>',
 groups:'<svg viewBox="0 0 24 24"><rect x="3" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.5"/></svg>',
 agents:'<svg viewBox="0 0 24 24"><path d="M12 22v-5M9 8V2M15 8V2M6 8h12v5a6 6 0 0 1-12 0z"/></svg>',
 search:'<svg viewBox="0 0 24 24"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>',
 filter:'<svg viewBox="0 0 24 24"><path d="M22 3H2l8 9.5V19l4 2v-8.5z"/></svg>',
 refresh:'<svg viewBox="0 0 24 24"><path d="M21 12a9 9 0 1 1-2.6-6.4"/><path d="M21 3v6h-6"/></svg>',
 plus:'<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/><path d="M12 8v8M8 12h8"/></svg>',
 play:'<svg viewBox="0 0 24 24"><path d="M8 5.5v13l11-6.5z"/></svg>',
 pause:'<svg viewBox="0 0 24 24"><path d="M9 5v14M15 5v14"/></svg>',
 sound:'<svg viewBox="0 0 24 24"><path d="M11 5 6 9H2v6h4l5 4z"/><path d="M15.5 8.5a5 5 0 0 1 0 7M19 5a10 10 0 0 1 0 14"/></svg>',
 muted:'<svg viewBox="0 0 24 24"><path d="M11 5 6 9H2v6h4l5 4z"/><path d="m22 9-6 6M16 9l6 6"/></svg>',
 clock:'<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>',
 more:'<svg viewBox="0 0 24 24"><circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/></svg>',
 menu:'<svg viewBox="0 0 24 24"><path d="M4 6h16M4 12h16M4 18h16"/></svg>',
 prev:'<svg viewBox="0 0 24 24"><path d="m15 18-6-6 6-6"/></svg>',
 next:'<svg viewBox="0 0 24 24"><path d="m9 18 6-6-6-6"/></svg>',
 x:'<svg viewBox="0 0 24 24"><path d="M18 6 6 18M6 6l12 12"/></svg>',
 win:'<svg viewBox="0 0 24 24"><path d="M3 5.5 11 4.4v7.1H3zM12 4.2 21 3v8.5h-9zM3 12.5h8v7.1L3 18.5zM12 12.5h9V21l-9-1.2z" fill="currentColor" stroke="none"/></svg>',
 mac:'<svg viewBox="0 0 24 24"><path d="M16.7 12.7c0-2.5 2-3.6 2.1-3.7-1.2-1.7-3-1.9-3.6-1.9-1.5-.2-3 .9-3.8.9-.8 0-2-.9-3.3-.8-1.7 0-3.2 1-4.1 2.5-1.8 3-.5 7.5 1.3 10 .8 1.2 1.8 2.6 3.1 2.5 1.3 0 1.7-.8 3.3-.8s2 .8 3.3.8c1.4 0 2.2-1.2 3-2.5.9-1.4 1.3-2.7 1.3-2.8 0 0-2.6-1-2.6-4.2zM14.3 5.5c.7-.8 1.1-2 1-3.1-1 0-2.2.7-2.9 1.5-.6.7-1.2 1.9-1 3 1.1.1 2.2-.6 2.9-1.4z" fill="currentColor" stroke="none"/></svg>',
 linux:'<svg viewBox="0 0 24 24"><circle cx="12" cy="9" r="5"/><path d="M7 14c-2 2-3 5-2 7h14c1-2 0-5-2-7"/><circle cx="10" cy="8" r=".6" fill="currentColor"/><circle cx="14" cy="8" r=".6" fill="currentColor"/></svg>',
 logo:'<svg viewBox="0 0 24 24" fill="none"><rect x="1.5" y="1.5" width="21" height="21" rx="5.5" stroke-width="1.6"/><path d="M7.4 8.2L12 16.2L16.6 8.2" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"/></svg>',
 docs:'<svg viewBox="0 0 24 24"><path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20V3H6.5A2.5 2.5 0 0 0 4 5.5z"/><path d="M4 19.5A2.5 2.5 0 0 0 6.5 22H20v-5"/></svg>',
 downloads:'<svg viewBox="0 0 24 24"><path d="M12 3v12m0 0-4-4m4 4 4-4"/><path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"/></svg>',
 chat:'<svg viewBox="0 0 24 24"><path d="M21 12a8 8 0 0 1-11.6 7.1L4 20l1-4.4A8 8 0 1 1 21 12z"/></svg>',
 command:'<svg viewBox="0 0 24 24"><path d="M4 17l6-6-6-6M12 19h8"/></svg>',
 shield:'<svg viewBox="0 0 24 24"><path d="M12 3 4 6v6c0 4.6 3.4 8.4 8 9 4.6-.6 8-4.4 8-9V6z"/></svg>',
 keys:'<svg viewBox="0 0 24 24"><rect x="2" y="6" width="20" height="12" rx="2"/><path d="M6 10h.01M10 10h.01M14 10h.01M18 10h.01M7 14h10"/></svg>',
 pointer:'<svg viewBox="0 0 24 24"><path d="M5 3l14 7-6 2-2 6z"/></svg>',
 check:'<svg viewBox="0 0 24 24"><path d="M5 12l5 5L20 7"/></svg>',
 info:'<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/></svg>',
 pip:'<svg viewBox="0 0 24 24"><rect x="2.5" y="4" width="19" height="16" rx="2"/><rect x="12" y="12" width="7" height="5" rx="1"/></svg>',
 metrics:'<svg viewBox="0 0 24 24"><path d="M3 12h4l3-8 4 16 3-8h4"/></svg>',
 zoom:'<svg viewBox="0 0 24 24"><circle cx="11" cy="11" r="7"/><path d="M20 20l-4-4M11 8v6M8 11h6"/></svg>',
 up:'<svg viewBox="0 0 24 24"><path d="M12 19V5M5 12l7-7 7 7"/></svg>',
 trash:'<svg viewBox="0 0 24 24"><path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/></svg>',
 upload:'<svg viewBox="0 0 24 24"><path d="M12 16V4M7 9l5-5 5 5M4 20h16"/></svg>',
};

const NOW=()=>Math.floor(Date.now()/1000);

// The sign-in, with the address when the console knows it, so it opens on the
// ways in rather than asking who this is again. Signing in comes back to this
// page: inside a frame on another site the Connect page is the one that may be
// shown, and the console is not.
function signInFor(){
  const q=new URLSearchParams();
  const who=typeof ME_USER!=='undefined'&&ME_USER&&ME_USER.email;
  if(who)q.set('email',who);
  q.set('next',location.pathname+location.search+location.hash);
  location.replace('/login?'+q);
}

// What every list is narrowed to, on its way to the app server. Every list is asked
// the same way: a column's value, null for a column that is empty (?column=),
// and ranges as column_from and column_to.
const qs=o=>Object.entries(o)
  .filter(([,v])=>v!==''&&v!==undefined)
  .map(([k,v])=>k+'='+(v===null?'':encodeURIComponent(v))).join('&');

// A whole list, however long: two hundred rows a call, the most one call
// answers, page after page until the app server's total is reached. Answered in
// the list's own shape, so a loader reads it as it reads one page.
async function readAll(path,key,query={}){
  const rows=[];
  for(let page=0;;page++){
    const r=await api(path+'?'+qs({...query,page,limit:200}));
    rows.push(...r[key]);
    if(!r[key].length||rows.length>=r.total)return {[key]:rows,total:r.total};
  }
}

// What keeps a password manager's fill menu off a field that only carries
// keys -- a terminal's or a screen's hidden input -- where it would sit in a
// corner of the page offering logins.
const NOT_A_LOGIN='data-bwignore="true" data-1p-ignore="true" data-lpignore="true" data-form-type="other"';
const notALogin=el=>{if(el)for(const a of NOT_A_LOGIN.split(' ')){const [k,v]=a.split('=');el.setAttribute(k,v.replace(/"/g,''))}};
// A person's name as one line, first then last; blank where they gave none.
const personName=u=>[u&&u.first_name,u&&u.last_name].filter(Boolean).join(' ');
// A person's initials: first and last name's first letters, or only the
// first where there is one word. An email address is one word: k@gmail.com
// is K. Anything in angle brackets, an address after a name, is left out.
const initials=who=>{
  const w=String(who||'').replace(/<.*>/,'').trim().split(/\s+/).filter(Boolean);
  return w.length?(w[0][0]+(w.length>1?w[w.length-1][0]:'')).toUpperCase():'';
};

// Whether the account signed in may put a Policy on a Device: one of its
// Assignable Policies, as /api/me lists them in policy_ids.
const allowedPolicy=id=>Boolean(id)&&((typeof ME_USER!=='undefined'&&ME_USER&&ME_USER.policy_ids)||[]).includes(id);

// The account signed in, as /api/me answers it: its member row, its 2FA and
// which Session this browser is on, and what the console needs to draw
// itself. id is its user_id, as everywhere a person is looked up.
async function readMe(){
  const m=await api('/me');
  return m&&{...m,id:m.user_id};
}

// The app server is the one source of an error's text: its error is shown as
// it said it. The browser adds words only for what the server never sees: a
// reply with no JSON error in it, such as a proxy's page, and no reply at all.
async function api(path,options={}){
  let r;
  try{r=await fetch('/api'+path,{headers:{'content-type':'application/json'},...options,
    body:options.body?JSON.stringify(options.body):undefined})}
  catch(e){throw new Error('Server unreachable.')}
  const t=await r.text();
  let b={};
  try{b=t?JSON.parse(t):{}}
  catch(e){b={}}
  const said=b.error||`HTTP ${r.status} ${r.statusText}.`;
  if(r.status===401){signInFor();throw new Error(said)}
  if(!r.ok) throw new Error(said);
  return b;
}

// Only a connection has a status: a Device is as each of its connections
// is. Whether one is online is read from its two timestamps, each written
// when it happens: the newer wins. A tie is online, as at the app server: a
// restart closes and reconnects in one second.
const isOnline=n=>{
  const on=n.online_since||0;
  return on>0&&on>=(n.offline_since||0);
};
const deviceStatus=n=>isOnline(n)?'online':'offline';
// Since when it has been as it is: online since it last came online, offline
// since it last went offline.
const sinceOf=n=>(isOnline(n)?n.online_since:n.offline_since)||0;
// The status as a sentence: "Online since 28 Nov 2026, 09:14".
const statusSince=n=>`${n.status==='online'?'Online':'Offline'}${n.since?' since '+stamp(n.since):''}`;
// Read with resolve=true, a row carries the records its ids name, and their
// names are shown from there.
// A Device's connections, its daemon first: what it is reached through. A
// Device with no daemon is a Jump Device, and reads as its first connection
// wherever one connection stands for it.
const asConnection=c=>({id:c.id,name:c.name,protocol:c.protocol,address:c.address||'',port:c.port||'',path:c.path||'',
  jumpServer:c.jump_server_id||'',status:deviceStatus(c),since:sinceOf(c),accessed:c.last_accessed_at||0});
const asDevice=n=>{
  const connections=(n.connections||[]).map(asConnection);
  const daemon=connections.find(c=>c.protocol==='daemon')||null;
  const first=daemon?null:connections[0]||null;
  return {id:n.id,policy:n.policy_id,segment:n.segment_id||'',
  group:n.group_id||'',
  policyName:n.policy?n.policy.name:NO_POLICY.name,groupName:n.group?n.group.name:'',
  segmentName:n.segment?n.segment.name:'',
  name:n.name,host:n.hostname,connections,daemon,
  jumpServer:first?first.jumpServer:'',address:first?first.address:'',port:first?first.port:'',protocol:first?first.protocol:'',
  os:n.os,osn:n.os_version||n.os,
  // False where an installed Device said it has no desktop: the Shell alone.
  desktop:n.desktop!==0,ver:n.vsdaemon_version||'?',installed:n.installed,
  runAs:n.run_as,
    // Shown as online while any connection is: the page's own reading, since
    // only a connection has a status at the app server.
    status:connections.some(c=>c.status==='online')?'online':'offline',
  agentNotes:n.agent_notes||'',

  localIps:(n.local_ips||'').split(',').filter(Boolean),
  compliant:!!n.compliant,
  // Who shared it, on a Device reached only through an invite; and whether
  // it is a temporary session, in the Segment its code named, where Install
  // starts. Sessions and shares are listed in Action Devices, and in no
  // other.
  sharedBy:n.shared_by||'',session:n.session===true,jumpServerOn:n.jump_server===true,
  notes:n.person_notes||''};
};

// Every setting is one of three levels -- disabled, prompt, allow -- for people
// and for agents apart. Anything else, or nothing, reads as disabled.
const asLevel=v=>v==='prompt'||v==='allow'?v:'disabled';
const asPolicy=p=>({id:p.id,name:p.name,desc:p.description||'',
  connect:asLevel(p.person_connect),
  commands:asLevel(p.person_commands),
  view:asLevel(p.person_screen_view),
  control:asLevel(p.person_screen_control),
  files:asLevel(p.person_files),
  elevate:asLevel(p.person_elevate),
  jumpServer:asLevel(p.jump_server),
  agentConnect:asLevel(p.agent_connect),
  agentCommands:asLevel(p.agent_commands),
  agentView:asLevel(p.agent_screen_view),
  agentControl:asLevel(p.agent_screen_control),
  agentFiles:asLevel(p.agent_files),
  agentElevate:asLevel(p.agent_elevate)});

// The settings, as the console and the Connect page hold them: the list of
// keys read into one object. The role is not on it: that comes with readMe.
let SETTINGS={};
const asSettings=r=>{
  const v=Object.fromEntries(r.settings.map(s=>[s.key,s.value]));
  const sign=v.sign_in||{},pw=sign.password||{},sso=sign.sso||{},iap=sign.iap||{},
    two=v.two_factor||{},own=v.personal_devices||{},mail=v.mail||{};
  return {personalDevices:!!own.enabled,personalLimit:own.limit,retention:v.retention_days,
    deleteDays:v.delete_inactive_days,
    passwordOn:!!pw.enabled,twoFactor:two.method||'off',
    ssoOn:!!sso.enabled,ssoIssuer:sso.issuer||'',ssoClient:sso.client_id||'',
    iapOn:!!iap.enabled,iapHeader:iap.header||'',iapKeys:iap.keys_url||'',iapIssuer:iap.issuer||'',
    iapAudience:iap.audience||'',iapEmailClaim:iap.email_claim||'email',
    mailHost:mail.host||'',mailPort:mail.port,mailUser:mail.user||'',mailPasswordSet:!!mail.password_set,
    mailFrom:mail.from||''};
};
// What is written for people and agents, as /api/instructions answers it for
// this person: everything they may read, or on the Connect page what applies to
// its Device.
let INSTRUCTIONS=[];
const instructionsOn=id=>INSTRUCTIONS.find(x=>x.id===id)||{};


const NO_POLICY={id:'',name:'None',desc:'No Policy.',
  connect:'disabled',commands:'disabled',view:'disabled',control:'disabled',files:'disabled',elevate:'disabled',
  agentConnect:'disabled',agentCommands:'disabled',agentView:'disabled',agentControl:'disabled',agentFiles:'disabled',agentElevate:'disabled'};

const store={get(k){try{return localStorage.getItem(k)}catch(e){return null}},set(k,v){try{localStorage.setItem(k,v)}catch(e){}}};

// A count and its noun: one Device, two Devices.
const esc=s=>String(s??'').replace(/[&<>"]/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));
// A join code as a person reads it: the number in groups of three, 123-456
// or 123-456-789. It is sent as the plain number.
const codeShown=n=>(String(n??'').match(/.{1,3}/g)||[]).join('-');

// A value as it is written into an inline handler: as JSON, so it arrives as
// the string, number or boolean it is, then escaped for the attribute around
// it, so nothing in it can end that attribute or the quote it sits in.
const literal=v=>esc(JSON.stringify(v));
// An inline handler calling fn with these arguments.
const call=(fn,...args)=>`${fn}(${args.map(literal).join(',')})`;

// A dropdown's choices, the chosen one selected: each one's value and the
// words shown for it, read off it by value and label -- a record's id and name
// unless the caller says otherwise. A list not read yet is one that says so.
const pickOptions=(list,chosen,{value=x=>x.id,label=x=>x.name}={})=>!list
  ?'<option value=""></option>'
  :list.map(x=>`<option value="${esc(value(x))}" ${value(x)===chosen?'selected':''}>${esc(label(x))}</option>`).join('');
// For choices written as [value, label] pairs.
const PAIRS={value:x=>x[0],label:x=>x[1]};

// The line a list or a panel shows in place of rows it does not have: none,
// or what went wrong reading them. Worded here once. Still reading shows
// nothing: the bar at the top says so.
const stateLine=(kind,detail)=>kind==='reading'
  ?''
  :kind==='failed'?`<div class="empty"><b>Could Not Read It</b>${esc(detail)}</div>`
  :`<div class="empty"><b>Empty</b>${detail||''}</div>`;

// What a panel reads the first time it is shown -- a dialog's Devices, its
// Audit -- held in a cache under a key: {loading:true}
// while it is asked for, then what loader answered or {error}, and the page
// drawn again when it lands. A key held is not asked for again until its cache
// is emptied, and every cache is emptied at once, by emptyCaches(), when a
// dialog closes and when everything is read again. A paged one is asked again
// when page is not the page it holds, keeps the rows on screen until the new
// ones arrive, and a page overtaken by another lands nowhere.
const CACHES=new Set();
function lazy(cache,key,loader,page){
  CACHES.add(cache);
  const held=cache[key];
  if(held&&held.page===page)return;
  cache[key]={page,rows:held&&held.rows,total:held&&held.total,loading:!(held&&held.rows)};
  const wanted=()=>page===undefined||!!cache[key]&&cache[key].page===page;
  loader().then(got=>{if(wanted())cache[key]={page,...got}},
    e=>{if(wanted())cache[key]={page,error:e.message}})
    .then(()=>render());
}
const emptyCaches=()=>CACHES.forEach(cache=>{for(const k of Object.keys(cache))delete cache[k]});
// A panel read that way, as it stands: a line while it is read, a line when it
// could not be, else draw with what arrived. A panel with words of its own for
// either passes them.
const lazyView=(entry,draw,{reading,failed}={})=>!entry||entry.loading
  ?(reading===undefined?stateLine('reading'):reading)
  :entry.error?(failed?failed(entry.error):stateLine('failed',entry.error))
  :draw(entry);
// One way to say a span of time everywhere: 5m, 3h, 2d, with no space. ago is
// how long since, until how long left.

// Every time the app shows is one shape, in this browser's zone:
// 12/18/25 5:00PM. None is Never.
const stamp=t=>{
  if(!t)return 'Never';
  const d=new Date(t*1000),h=d.getHours();
  return `${d.getMonth()+1}/${d.getDate()}/${String(d.getFullYear()).slice(-2)} ${h%12||12}:${String(d.getMinutes()).padStart(2,'0')}${h<12?'AM':'PM'}`;
};
const b=(t,c='')=>`<span class="b ${c}">${t}</span>`;
const dot=n=>`<i class="dot ${n.status==='online'?'ok':''}"></i>`;

const osIcon=n=>n.protocol?I.devices:I[n.os==='windows'?'win':'linux'];
// A connection's mark: its Device's operating system for its daemon, or its
// protocol's.
const connIcon=(n,c)=>c.protocol==='daemon'?I[n.os==='windows'?'win':'linux']:I[{http:'web',https:'web',ssh:'command',rdp:'screen'}[c.protocol]]||I.devices;
// How a protocol is written, and the port each answers on unless told
// otherwise (common.Protocols).
const PROTOCOL_NAME={ssh:'SSH',http:'HTTP',https:'HTTPS',rdp:'RDP'};
const PROTOCOL_PORT={ssh:22,http:80,https:443,rdp:3389};
// Whether a protocol is a Web page, opened in a browser on the Jump Server.
const onPage=protocol=>protocol==='http'||protocol==='https';
// Where a connection answers: a page's address, or the protocol and its
// address and port.
const connWhere=c=>onPage(c.protocol)?`${c.protocol}://${c.address}:${c.port}${c.path||'/'}`:`${PROTOCOL_NAME[c.protocol]} · ${c.address}:${c.port}`;
// A connection as a chip: whether it answers, its mark and its name.
const connChip=(n,c)=>`<span class="conn" title="${esc(c.protocol==='daemon'?OS_NAME[n.os]||n.os:connWhere(c))}"><i class="dot ${c.status==='online'?'ok':''}"></i>${connIcon(n,c)}${esc(c.name)}</span>`;
const OS_NAME={windows:'Windows',linux:'Linux'};
// The Device reports os and os_version separately -- "windows" and "11 (build
// 26200)" -- because the version alone is what it knows.
const osi=n=>{
  const name=OS_NAME[n.os]||n.os;
  const version=n.osn&&n.osn!==n.os?' '+n.osn:'';
  return `<span>${osIcon(n)}${esc(name+version)}</span>`;
};

const mode=n=>n.installed?b('Installed'):b('Session','warn');

// The account the service runs as, by the name its own system gives it.
const acct=n=>b(n.runAs==='system'?(n.os==='windows'?'SYSTEM':'root'):n.runAs==='admin'?'Administrator':'User Account',
                n.runAs==='system'?'bad':n.runAs==='admin'?'warn':'');
const ico=(name,cls)=>I[name].replace('<svg',`<svg class="${cls}"`);
// No title anywhere: a tooltip is a second interface that only appears on
// hover, says what the control already says, and does not exist on a phone at
// all.
const btn=(t,c='',oc='',ic='',ti='')=>`<button class="btn ${c}" type="button"${
  ti?` aria-label="${esc(ti)}"`:''}${
  oc?` onclick="hold(this,()=>{return ${oc}})"`:''}>${ic?I[ic]:''}${t}</button>`;

// A table with no rows is the Empty box every empty list is, not a header over
// nothing.
const table=(cols,rows,cls='')=>!rows?stateLine('empty'):`<div class="tw${cls?' '+cls:''}"><table><thead><tr>${cols.map(c=>
  c&&typeof c==='object'
    ?`<th class="sort${c.on?' on':''}${c.asc?' asc':''}" onclick="${c.onclick}">${esc(c.label)}</th>`
    :`<th>${esc(c)}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table></div>`;

// A label names the field it stands over, when that field has an id to name.
const forOf=control=>{const m=/^\s*<(?:input|select|textarea)\b[^>]*\bid="([^"]+)"/.exec(control);return m?` for="${m[1]}"`:''};
const field=(label,control,hint)=>`<div class="field"><label${forOf(control)}>${label}</label>${control}${hint?`<span class="hint">${hint}</span>`:''}</div>`;

const namedPanel=(label,...rows)=>`<div class="field"><label>${label}</label>
  <div class="rows">${rows.filter(Boolean).join('')}</div></div>`;
// Every tab of every dialog is one setting panel, and every setting on it is
// one of two rows. pickRow for an answer that sits beside its label -- typed,
// chosen or ticked. blockRow for one that sits under it -- a script body, an
// instruction, a note; the only shape that takes the full
// width, because a line of script has nowhere else to go.
const pickRow=(label,control)=>`<label class="pick"><span>${label}</span>${control}</label>`;
// A block holding one field is that field's label, so a screen reader names
// the field and a click on the words lands in it; one holding more is a group.
const ONE_FIELD=/^\s*<(textarea|input|select)\b(?![\s\S]*<(textarea|input|select|button)\b)/;
const blockRow=(label,control)=>ONE_FIELD.test(control)
  ?`<label class="block"><span>${label}</span>${control}</label>`
  :`<div class="block"><span>${label}</span>${control}</div>`;
const panel=(...rows)=>`<div class="field"><div class="rows">${rows.filter(Boolean).join('')}</div></div>`;
// A panel under a title of its own, for a dialog in parts.
const section=(title,...rows)=>`<div class="field"><label>${title}</label><div class="rows">${rows.filter(Boolean).join('')}</div></div>`;

const closeX=oc=>`<button class="btn icon right" type="button" aria-label="Close"
  aria-label="Close" onclick="${oc}">${I.x}</button>`;

// ---- instructions for people ----
const ACK_PREFIX='vs.ack.';
// Small, fast and stable: this only ever answers "is this the same text".
function ackPrint(text){
  let h=2166136261;
  for(let i=0;i<text.length;i++){h^=text.charCodeAt(i);h=Math.imul(h,16777619)}
  return (h>>>0).toString(36)+'.'+text.length;
}
// Unticked lives here and nowhere else -- not sessionStorage, which survives a
// reload and would not have answered what was asked.
const ACK_MEM=new Map();
function ackRead(key){
  if(ACK_MEM.has(key))return ACK_MEM.get(key);
  try{return localStorage.getItem(key)}catch(e){return null}
}
function ackWrite(key,print,remember){
  if(remember){
    try{localStorage.setItem(key,print);return}catch(e){}
  }
  ACK_MEM.set(key,print);
}
// One instruction: what it is, where it came from, and whether it is new here.
function ackDue(kind,id,name,text){
  const said=String(text||'').trim();
  if(!id||!said||ackRefused(kind,id))return null;
  const key=ACK_PREFIX+kind+'.'+id,print=ackPrint(said);
  if(ackRead(key)===print)return null;
  return {kind,id,name,text:said,key,print};
}

// Declining has to stick for a moment or the same dialog is raised by the very
// next render and there is no way past it.
let ACK=null,ACK_REMEMBER=false;
const ACK_NO=new Set();
const ackRefused=(kind,id)=>ACK_NO.has(kind+'.'+id);
function ackAsk(items){
  const due=items.filter(Boolean);
  if(!due.length)return false;
  ACK={due};
  ACK_REMEMBER=false;
  render();
  return true;
}
// The checkbox's own checked-ness is not read at submit time: a render while
// the dialog is open -- data arriving for the page underneath it, most commonly
// -- tears the dialog down and redraws it from this template, and a redraw with
// `checked` hardcoded put the box back however it started regardless of what
// was clicked.
function ackRemember(on){ACK_REMEMBER=on}
function ackAccept(){
  for(const item of (ACK?ACK.due:[]))ackWrite(item.key,item.print,ACK_REMEMBER);
  // Whatever was interrupted to ask this gets to finish.
  const go=ACK?ACK.onAccept:null;
  ACK=null;
  if(go)go();else render();
}
function ackDecline(){
  for(const item of (ACK?ACK.due:[]))ACK_NO.add(item.kind+'.'+item.id);
  if(ACK&&ACK.back)ACK.back();
  ACK=null;
  render();
}
function ackModal(a){
  const one=a.due.length===1;
  return `<dialog class="ask" oncancel="event.preventDefault();ackDecline()">
    <form onsubmit="event.preventDefault();ackAccept()">
    <div class="mhead"><h2>${esc(one?a.due[0].name:'Before You Start')}</h2></div>
    <div class="mbody">${a.due.map(item=>`<div class="field">
        ${one?'':`<label>${esc(item.name)}</label>`}
        <p class="ackline">${esc(item.text)}</p></div>`).join('')}
      <!-- No id on this box, and never id="ackRemember": a form exposes its own
           controls by id as properties of itself, and the form sits above the
           document in an inline handler's scope, so that id would make the
           ackRemember below resolve to this input instead of the function --
           the call then throws where nothing is watching, and every answer is
           written as if the box had been left unticked. -->
      <label class="check"><input type="checkbox" onchange="ackRemember(this.checked)" ${ACK_REMEMBER?'checked':''}>
        <span>Remember</span></label></div>
    <div class="mfoot"><div class="right">${btn('Decline','','ackDecline()')}
      <button class="btn p" type="submit">Accept</button></div></div>
  </form></dialog>`;
}

// The instructions in the settings, asked and declined under the one row's id.
const SETTINGS_ROW='1';
function ackForSettings(){
  return ackAsk([ackDue('settings',SETTINGS_ROW,'ViewScale',instructionsOn('settings').person_instruction)]);
}

// Declining is not "carry on anyway": what the instruction guards is not shown
// until it is accepted.
function ackAgain(kind,id){
  ACK_NO.delete(kind+'.'+id);
  render();
}
function ackWall(kind,id,name){
  return `<div class="empty"><b>No Access</b>
    <span>${esc(name)} has instructions for people, and they were declined.</span>
    ${btn('Read It Again','p',call('ackAgain',kind,id))}</div>`;
}

let ASK=null;
function ask(spec){ASK=spec;render()}
function askClose(){ASK=null;render()}
function askGo(){
  const a=ASK;
  const typed=a.type?val('askType'):'';
  if(a.type&&typed!==a.type)return;
  const given=a.prompt?(val('askInput')||a.placeholder||''):'';
  if(a.prompt&&!given)return;
  const chosen=a.choose?val('askChoose'):'';
  ASK=null;render();
  if(a.go)a.go(given,chosen);
}
// Every failure is one toast, with the message as the server said it, in the
// code face. It blocks nothing: it sits at the foot of the window over the
// page, goes after 8 seconds unless the pointer is on it, and × takes it
// away. A newer one takes an older one's place.
function toast(text){
  if(!text)return;
  document.querySelector('.toast')?.remove();
  const t=document.createElement('div');
  t.className='toast';t.setAttribute('role','alert');
  t.innerHTML=`${I.warn}<code>${esc(text)}</code><button type="button" class="x" aria-label="Dismiss">${I.x}</button>`;
  let timer=null;
  const go=()=>t.remove(),wait=()=>{clearTimeout(timer);timer=setTimeout(go,8000)};
  t.querySelector('.x').onclick=go;
  t.onmouseenter=()=>clearTimeout(timer);
  t.onmouseleave=wait;
  // In the top layer, so an open dialog never covers it.
  t.popover='manual';
  document.body.append(t);
  t.showPopover?.();
  wait();
}
const fail=e=>toast(e&&e.message||String(e));

// Deleting a Device takes it off the computer too: a temporary session ends,
// an install uninstalls, a Jump Device is no longer carried. Its activity
// stays on the Audit. The Device dialog, the Connect page and WebMCP all come
// here, so each asks first and fails the same way. then runs once it is
// deleted.
const deletes=n=>n&&(n.installed||n.protocol)?'Remove':'End';
function deleteDevice(n,{then}={}){
  const remove=deletes(n)==='Remove';
  ask({title:remove?'Remove This Device?':'End This Session?',
    body:n.installed?'ViewScale will be uninstalled from this computer.':'',
    ok:deletes(n),danger:true,go:async()=>{
      try{await api(`/devices/${n.id}`,{method:'DELETE'})}
      catch(e){return fail(e)}
      if(then)await then();
    }});
}
function askModal(a){
  return `<dialog class="ask" oncancel="event.preventDefault();askClose()">
    <form onsubmit="event.preventDefault();hold(this.querySelector('[type=submit]'),()=>{return askGo()})">
    <div class="mhead"><h2>${esc(a.title)}</h2>${closeX('askClose()')}</div>
    <div class="mbody">${a.body?`<p class="hint${a.danger?' warn':''}">${esc(a.body)}</p>`:''}
      ${a.code?`<pre class="code">${esc(a.code)}</pre>`:''}
      ${a.type?field('Name',
        `<input id="askType" autocomplete="off" spellcheck="false">`):''}
      ${a.prompt?field(a.prompt,
        `<input id="askInput" autocomplete="off" autofocus>`):''}
      ${a.shown?`<input class="mono" readonly aria-label="${esc(a.title)}" value="${esc(a.shown)}" onfocus="this.select()">`:''}
      ${a.choose?field(a.choose.label,`<select id="askChoose">${pickOptions(a.choose.options,a.choose.chosen,PAIRS)}</select>`):''}</div>
    ${a.go?`<div class="mfoot"><div class="right">${btn('Cancel','','askClose()')
      +`<button class="btn ${a.danger?'d':'p'}" type="submit">${esc(a.ok||'Confirm')}</button>`}</div></div>`
      :a.code?`<div class="mfoot"><div class="right">${btn('Close','','askClose()')}</div></div>`:''}
  </form></dialog>`;
}

// A number the way its type means it.
const SIZES=['B','KB','MB','GB','TB','PB'];
function sizeOf(n,dp){
  let i=0,v=Number(n);
  while(v>=1024&&i<SIZES.length-1){v/=1024;i++}
  const places=dp===undefined?(i===0?0:v<10?1:0):dp;
  return v.toFixed(places)+' '+SIZES[i];
}

const val=id=>{const el=document.getElementById(id);return el?el.value.trim():''};

// A bar's width, which is a number the render worked out rather than a style
// anybody wrote.
function paintBars(root=document){
  root.querySelectorAll('[data-fill]').forEach(el=>{el.style.width=el.dataset.fill+'%'});
}

const fact=(label,value)=>`<div class="r"><span class="m">${label}</span>
  <span class="row right">${value}</span></div>`;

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
