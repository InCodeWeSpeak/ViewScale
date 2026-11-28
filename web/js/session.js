// The shared terminal on the Connect page, in the screen's place: a Device's
// Shell or an SSH Jump Device's login. A Web Jump Device's page and an RDP
// Jump Device's desktop are shown on the Screen itself (connect.js), which
// asks an RDP sign-in of its own. There is one of each, shared by everybody on
// it, people and agents: opening it joins what runs and shows what it shows
// now. A Shell opens by itself; an SSH Jump Device nobody is signed in to asks for a sign-in,
// whose password and key go sealed, are used once and are kept nowhere.
// Leaving never signs out: a shell or an SSH login goes on signed in for
// whoever comes next, as a computer left unlocked does.
//
// The page redraws itself every few seconds, and a terminal or a half-typed
// password cannot be drawn again, so they live in one element kept
// here and put back after each draw.

const FRAME_SESSION=6;
// hostKey is the SSH host key fingerprint a host_key_changed refusal named,
// which the next sign-in trusts in place of the one held.
const SESSION={host:null,form:null,box:null,term:null,fit:null,on:false,asked:false,
  signIn:false,stopped:false,note:'',hostKey:''};

function sessionBuild(){
  if(SESSION.host)return SESSION.host;
  const host=document.createElement('div');
  host.className='jumphost';
  // Only an SSH Jump Device nobody is signed in to asks for anything.
  host.innerHTML=`<form class="jumpform" onsubmit="event.preventDefault();sessionConnect()" hidden>
    ${pickRow('Username','<input id="rtUser" autocomplete="off" required>')
      +pickRow('Password','<input id="rtPass" type="password" autocomplete="off">')
      +pickRow('Private key','<textarea id="rtKey" rows="3" autocomplete="off" spellcheck="false"></textarea>')}
    <div class="row"><button class="btn p" type="submit" id="rtGo">Connect</button></div>
  </form><div class="jumpterm" hidden></div>`;
  SESSION.host=host;
  SESSION.form=host.querySelector('.jumpform');
  SESSION.box=host.querySelector('.jumpterm');
  return host;
}

// The status line, as a screen's says Connecting and the rest.
const sessionState=()=>SESSION.on?'live':SESSION.asked||(!SESSION.signIn&&!SESSION.stopped)?'connecting':SESSION.note?'stopped':'idle';
function sessionLine(){
  switch(sessionState()){
    case 'live':return '';
    case 'connecting':return 'Connecting…';
    case 'stopped':return SESSION.note;
    default:return '';
  }
}
// The play button leaves the session and joins it again. Leaving signs nobody
// out.
const sessionToggleShown=()=>SESSION.on||SESSION.asked||!SESSION.signIn;
function sessionToggle(){
  if(SESSION.on||SESSION.asked){SESSION.stopped=true;sessionLeave();return}
  SESSION.stopped=false;SESSION.note='';sessionConnect();render();
}

// sessionMount puts the kept element in the slot render() drew, and joins the
// session once there is a channel to join it on.
function sessionMount(){
  const slot=document.getElementById('sessionslot');
  if(!slot)return;
  slot.append(sessionBuild());
  // Moving the element takes the keyboard away from it: it is given back only
  // when the Shell was the last thing tapped, so opening a panel never
  // brings a phone's keyboard up.
  if(SESSION.on){sessionFit();if(SESSION.wantKeys)SESSION.term.focus({preventScroll:true})}
  else if(!SESSION.asked&&!SESSION.stopped&&!SESSION.signIn&&linkOpen())sessionConnect();
}

function sessionNote(text){
  SESSION.note=text;
  const el=document.getElementById('screenstate');
  if(el){el.textContent=sessionLine();el.className='screennote '+sessionState()}
}

function sessionTerminal(){
  if(SESSION.term)return SESSION.term;
  const term=new Terminal({cursorBlink:true,fontSize:14,scrollback:5000});
  SESSION.fit=new FitAddon.FitAddon();
  term.loadAddon(SESSION.fit);
  SESSION.box.hidden=false;
  term.open(SESSION.box);
  // xterm takes keys through a textarea of its own, which a password manager
  // would otherwise offer logins on.
  notALogin(SESSION.box.querySelector('textarea'));
  // The session is one size for everybody on it, whoever said so last, so
  // whoever types says theirs again: a terminal someone else made bigger fits
  // this window once more as soon as it is typed in.
  term.onData(d=>{sessionSized();linkPut(false,FRAME_SESSION,enc.encode(d))});
  term.onResize(s=>{SESSION.sizedAt=Date.now();linkSay('session.size',{cols:s.cols,rows:s.rows})});
  new ResizeObserver(sessionFit).observe(SESSION.box);
  SESSION.term=term;
  return term;
}

// sessionSized says this terminal's size again, at most every two seconds.
function sessionSized(){
  const t=SESSION.term;
  if(!t||Date.now()-(SESSION.sizedAt||0)<2000)return;
  SESSION.sizedAt=Date.now();
  linkSay('session.size',{cols:t.cols,rows:t.rows});
}
addEventListener('focus',()=>{if(SESSION.on){SESSION.sizedAt=0;sessionSized()}});
// Whether the keyboard belongs to the Shell: a tap on it says yes, a tap
// anywhere else no. A phone starts without, so entering the Shell does not
// cover half the screen before anybody types.
SESSION.wantKeys=!matchMedia('(pointer:coarse)').matches;
addEventListener('pointerdown',e=>{SESSION.wantKeys=Boolean(SESSION.box&&SESSION.box.contains(e.target))},true);
// The part of the page the on-screen keyboard leaves visible, for .acc.
if(window.visualViewport){
  const vv=visualViewport,root=document.documentElement.style;
  const seen=()=>{root.setProperty('--vvh',vv.height+'px');root.setProperty('--vvt',vv.offsetTop+'px');sessionFit()};
  vv.addEventListener('resize',seen);vv.addEventListener('scroll',seen);seen();
}

function sessionFit(){
  if(SESSION.fit&&!SESSION.box.hidden&&SESSION.box.clientWidth)SESSION.fit.fit();
}

// sessionConnect joins the session. A sign-in, where one is shown, goes with
// it once and is cleared.
function sessionConnect(){
  if(!linkOpen()||SESSION.asked)return;
  SESSION.stopped=false;
  const take=id=>{
    const el=document.getElementById(id);
    if(!el||SESSION.form.hidden)return '';
    const v=el.value;
    if(el.id!=='rtUser')el.value='';
    return v;
  };
  const trust=SESSION.form.hidden?'':SESSION.hostKey;
  SESSION.asked=true;SESSION.hostKey='';
  sessionNote('');
  linkCall('session.open',{user:take('rtUser'),password:take('rtPass'),key:take('rtKey'),
    host_key_fingerprint:trust||undefined,cols:120,rows:32})
    .then(()=>sessionSaid('session.open'),e=>sessionSaid('session.refused',{reason:e.message,code:e.reason}));
}

// Clear session ends the session for everybody on it and wipes what it kept:
// the shell starts over, an SSH login signs out, an RDP desktop closes, a page
// on the Screen opens again new. It says so in the status line, under
// everybody.
function sessionClear(){
  linkCall('session.clear',{}).catch(e=>pageShown()?screenSaid('screen.stopped',{reason:e.message,final:true}):sessionNote(e.message));
}

// Another connection shown: whatever this one showed is let go, and the
// next starts as a page opened on it does.
function sessionReset(){
  SESSION.on=false;SESSION.asked=false;SESSION.signIn=false;SESSION.stopped=false;SESSION.note='';SESSION.hostKey='';
  if(SESSION.term){SESSION.term.dispose();SESSION.term=null;SESSION.fit=null}
  if(SESSION.host){SESSION.form.hidden=true;SESSION.box.hidden=true;SESSION.box.textContent=''}
}

function sessionLeave(){
  linkSay('session.leave',{});
  sessionShut('');
}

// Off the session, for any reason: back to the start, saying why. A Shell
// or a page joins again by itself unless it was left by hand; an SSH
// Jump Device that asks for a sign-in shows it.
function sessionShut(why){
  SESSION.on=false;SESSION.asked=false;
  if(SESSION.host){
    SESSION.form.hidden=!SESSION.signIn;
    SESSION.form.querySelector('#rtGo').textContent=SESSION.hostKey?'Trust':'Connect';
    SESSION.box.hidden=true;
    if(SESSION.term){SESSION.term.dispose();SESSION.term=null;SESSION.fit=null}
    SESSION.box.textContent='';
    sessionNote(why||'');
  }
  render();
}

function sessionSaid(method,q){
  if(method==='session.open'){
    SESSION.on=true;SESSION.asked=false;SESSION.signIn=false;
    SESSION.form.hidden=true;
    sessionNote('');
    sessionTerminal();
    sessionFit();
    return render();
  }
  if(method==='session.refused'){
    const why=String(q.reason||'');
    // Nobody is signed in yet: ask for a sign-in rather than ask again.
    if(q.code==='sign_in'){SESSION.signIn=true;return sessionShut('')}
    // Another host key than the one held: the sign-in shows again, and
    // trusts the key named once signed in to.
    if(q.code==='host_key_changed'){
      SESSION.signIn=true;SESSION.hostKey=(why.match(/SHA256:[A-Za-z0-9+/]+/)||[''])[0];
      return sessionShut(why);
    }
    SESSION.stopped=true;
    return sessionShut(why);
  }
  // Ended under everybody -- cleared, somebody typed exit, the far end
  // closed. An SSH login needs signing in to again, so the sign-in shows,
  // saying why; the Shell waits for the play button rather than start another.
  if(method==='session.closed'){
    if(DEVICE&&DEVICE.protocol==='ssh'){SESSION.signIn=true;SESSION.stopped=false}
    else SESSION.stopped=true;
    sessionShut(String(q.reason||'Disconnected'));
  }
}

function sessionBytes(body){
  if(SESSION.term)SESSION.term.write(body.slice());
}

// What the Shell shows, as text: what a browser agent reads.
function sessionText(){
  const t=SESSION.term;
  if(!t)return '';
  const b=t.buffer.active,out=[];
  for(let i=0;i<b.length;i++){const line=b.getLine(i);if(line)out.push(line.translateToString(true))}
  return out.join('\n').replace(/\s+$/,'');
}
