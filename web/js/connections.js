/* The sessions section of the console. */


S.sessions=()=>{
  if(!can.admin()){redirectTo('devices');return''}
  const act=liveSession;
  // Active is not revoked and not run out; Closed is every other one.
  const list=sessions;
  const st=s=>s.revoked?b('Revoked','bad'):s.expires<NOW()?b('Expired'):b('Active','ok');
  return listPage({view:'sessions',total:TOTALS.sessions,
    cols:[sortTh('sessions','kind','Kind'),sortTh('sessions','user_id','Member'),
        sortTh('sessions','ip','Seen From'),'Browser',
        sortTh('sessions','last_used_at','Last Used'),sortTh('sessions','revoked_at','Status')],
    rows:list.map(s=>`<tr class="link" onclick="${open(s.id)}">
      <td><div class="row"><i class="dot ${act(s)?'ok':''}"></i>${b(esc(kindOf(s).toUpperCase()))}${youAre(s)}</div></td>
      <td>${esc(s.who.name)}<span class="sub">${esc(s.who.email)}</span></td><td><span class="mono">${esc(s.ip)}</span></td>
      <td>${s.kind==='api_key'?esc(s.name):browserOf(s.agent)}</td>
      <td>${stamp(s.used)}</td><td>${st(s)}</td></tr>`)});
};

// A Connection's own requests, read from the trail by its Session a page at a
// time when its Audit tab is opened, and again each time the dialog opens.
const SESSION_AUDIT={};
const sessionAudit=id=>trailOf(SESSION_AUDIT,id,{connection_id:id});
F.sessions=id=>{
  const s=sessions.find(x=>x.id===id);if(!s)return'';
  const active=!s.revoked&&s.expires>NOW();
  if(TAB===1)sessionAudit(s.id);
  // Who it is and what they came in with: a person's browser, or the kind of
  // agent.
  const title=`${esc(s.who.name)} - ${s.kind==='api_key'?esc(kindOf(s)+': '+s.name):s.kind==='agent'?esc(kindOf(s)):browserOf(s.agent)}`;
  const body=[
    panel(
      fact('Status',(s.revoked?b('Revoked','bad'):s.expires<NOW()?b('Expired'):b('Active','ok'))+' '+youAre(s)),
      fact('Member',`${esc(s.who.name)} <span class="m">${esc(s.who.email)}</span>`),
      fact('Kind',b(esc(kindOf(s).toUpperCase()))),
      fact('Sign-In',esc(wayName(s.via))),
      fact('Seen From',`<span class="mono">${esc(s.ip)}</span>`),
      fact('Browser',s.agent?browserOf(s.agent):'<span class="m">-</span>'),
      fact('User Agent',s.agent?`<span class="mono">${esc(s.agent)}</span>`:'<span class="m">-</span>'),
      fact('Started',stamp(s.created)),
      fact('Last Used',stamp(s.used))),
    lazyView(SESSION_AUDIT[s.id],trail=>trail.rows.length
      ?table(['When','Method','Path','Status','Operator','Device'],trail.rows.map(a=>auditRow(a,true)).join(''))+dialogPager(trailPages(trail))
      :stateLine('empty'))
  ][TAB];
  // Your own, or -- for an admin or the owner -- anybody's but the owner's: the
  // app server refuses the rest, so the button is not offered for them.
  const mine=s.user===ME(),may=can.admin()&&s.who.role!=='owner';
  return modal({title,save:null,tabs:['Details','Audit'],
    danger:active&&(mine||may)?btn('Revoke','d',call('revokeSession',s.id)):'',
    body});
};

async function revokeSession(id){
  await mutate(`/sessions/${id}`,{method:'DELETE'});
}
