/* The Instructions page of the console: everything written for people and
   agents, the organization's and every Segment's, Policy's and Group's. A
   Device's are on the Device. One record is open at a time: its People and
   Agents fields, and beside them what each will be shown, as they type. */

const INSTRUCTION_SECTIONS=[['organization','Organizations'],['segment','Segments'],['policy','Policies'],['group','Groups']];
const KIND_NAMES={organization:'Organization',segment:'Segment',policy:'Policy',group:'Group'};

// A Group's are a Power User's; the rest an Admin's. A Group worn by a Device
// they do not reach is refused when saved.
const mayInstruct=x=>x.kind==='group'?can.instruct():can.admin();

// The record open, what the list is searched for, and what has been typed and
// not saved, by record: kept here, since every draw builds the page again.
let SAID_PICK='',SAID_Q='',SAID_NOTE='';
const SAID_DRAFT={};
const saidPicked=()=>INSTRUCTIONS.find(x=>x.id===SAID_PICK)||INSTRUCTIONS.find(x=>x.kind==='organization')||INSTRUCTIONS[0];
const saidText=(x,which)=>{
  const d=SAID_DRAFT[x.id];
  return d&&d[which]!==undefined?d[which]:(which==='person'?x.person_instruction:x.agent_instruction)||'';
};

function saidPick(id){SAID_PICK=id;SAID_NOTE='';render()}
function saidSearch(q){SAID_Q=q;render()}
// Typing redraws only the previews, so the field keeps the keyboard.
function saidTyped(id,which,value){
  (SAID_DRAFT[id]=SAID_DRAFT[id]||{})[which]=value;
  const x=INSTRUCTIONS.find(y=>y.id===id);
  const box=document.getElementById('saidPreviews');
  if(x&&box)box.innerHTML=saidPreviews(x);
}

// What a person is shown on connecting: the organization's first, then this
// record's, the one being written outlined.
function saidPeople(x){
  const org=INSTRUCTIONS.find(y=>y.kind==='organization');
  const items=[...(org&&org!==x?[org]:[]),x].map(y=>{
    const text=saidText(y,'person');
    return text?`<div class="field${y===x?' now':''}"><label>${esc(y.name)}</label><p class="ackline">${esc(text)}</p></div>`:'';
  }).join('');
  return `<div class="saidcard"><div class="mhead"><h2>Before You Start</h2></div>
    <div class="mbody">${items||'<p class="m">Nothing to accept.</p>'}
      <label class="check"><input type="checkbox" disabled><span>Remember</span></label></div>
    <div class="mfoot"><div class="right"><span class="btn">Decline</span><span class="btn p">Accept</span></div></div></div>`;
}

// What an agent is answered by instructions, the same fields and the same next.
function saidAgents(x){
  const org=INSTRUCTIONS.find(y=>y.kind==='organization');
  const field=kind=>{
    const y=kind==='organization'?org:x.kind===kind?x:null;
    const text=y?saidText(y,'agent'):'';
    return `  "${kind}_instruction": ${text?esc(JSON.stringify(text)):'<span class="m">null</span>'},`;
  };
  return `<pre class="saidjson"><span class="m">instructions</span>
{
  "device": "…",
${['organization','segment','policy','group'].map(field).join('\n')}
  "device_instruction": <span class="m">null</span>,
  "next": <span class="hl">"Follow the instructions above, then call connect."</span>
}</pre>`;
}

const saidPreviews=x=>`<span class="saidlabel">People Preview</span>${saidPeople(x)}
  <span class="saidlabel">Agent Preview</span>${saidAgents(x)}`;

S.instructions=()=>{
  const x=saidPicked();
  if(!x)return page('',stateLine('empty'));
  const q=SAID_Q.trim().toLowerCase();
  const list=INSTRUCTION_SECTIONS.map(([kind,title])=>{
    const rows=INSTRUCTIONS.filter(y=>y.kind===kind&&(!q||y.name.toLowerCase().includes(q)));
    return rows.length?`<span class="saidlabel">${title}</span>${rows.map(y=>`<button type="button" class="saiditem${y===x?' on':''}"
      onclick="${call('saidPick',y.id)}">${esc(y.name)}</button>`).join('')}`:'';
  }).join('')||`<p class="m">None found.</p>`;
  const may=mayInstruct(x);
  const box=(which,label)=>`<label class="saidfield"><span class="saidlabel">${label}</span>
    <textarea id="said-${which}" ${may?'':'disabled'} oninput="saidTyped(${literal(x.id)},'${which}',this.value)">${esc(saidText(x,which))}</textarea></label>`;
  return page('',`<div class="saidpage">
    <div class="saidlist"><input id="saidSearch" placeholder="Search…" aria-label="Search" value="${esc(SAID_Q)}" oninput="saidSearch(this.value)">${list}</div>
    <div class="saideditor">
      <div class="saidhead"><h2>${esc(x.name)}</h2><span class="m">${KIND_NAMES[x.kind]||''}</span></div>
      ${box('person','People')}${box('agent','Agents')}
      ${may?saveFoot('saidDone',call('saveInstructions',x.id)):''}
    </div>
    <div class="saidpreviews" id="saidPreviews">${saidPreviews(x)}</div>
  </div>`);
};

async function saveInstructions(id){
  const x=INSTRUCTIONS.find(y=>y.id===id);
  if(!x)return;
  const person_instruction=saidText(x,'person'),agent_instruction=saidText(x,'agent');
  try{
    await api(`/instructions/${encodeURIComponent(id)}`,{method:'PATCH',body:{person_instruction,agent_instruction}});
    Object.assign(x,{person_instruction,agent_instruction});
    delete SAID_DRAFT[id];
    render();
    const said=document.getElementById('saidDone');
    if(said)said.textContent='Saved.';
  }catch(e){fail(e)}
}
