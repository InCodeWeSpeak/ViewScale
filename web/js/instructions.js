/* The Instructions page of the console: everything written for people and
   agents, the organization's and every Segment's, Policy's and Group's. A
   Device's are on the Device. The records are in the menu; one is open at a
   time, its People and Agents fields. */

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
// What is typed is kept by record until Save, since every draw builds the page
// again.
function saidTyped(id,which,value){
  (SAID_DRAFT[id]=SAID_DRAFT[id]||{})[which]=value;
}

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
  return page('',`<div class="saideditor">
      <div class="saidhead"><h2>${esc(x.name)}</h2><span class="m">${KIND_NAMES[x.kind]||''}</span></div>
      <p class="m">People and agents must accept these instructions before connecting.</p>
      ${box('person','People')}${box('agent','Agents')}
      ${may?saveFoot('saidDone',call('saveInstructions',x.id)):''}
    </div>`,
    `<div class="saidlist"><input id="saidSearch" placeholder="Search…" aria-label="Search" value="${esc(SAID_Q)}" oninput="saidSearch(this.value)">${list}</div>`);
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
