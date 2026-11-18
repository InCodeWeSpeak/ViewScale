/* The audit section of the console. */

S.audit=()=>{
  if(!can.admin()){redirectTo('devices');return''}
  return listPage({view:'audit',total:auditTotal,
    tools:`<span class="right">${btn('Export','','exportAudit()','','Export as CSV')}</span>`,
    cols:[sortTh('audit','ts','When'),'Method',sortTh('audit','path','Path'),
        sortTh('audit','status','Status'),
        sortTh('audit','actor_email','Operator'),sortTh('audit','device_name','Device')],
    rows:audit.map(a=>auditRow(a,true))});
};

// The Settings tab: how many days requests, signed-out Connections and
// archived Devices are kept.
S.auditsettings=()=>settingsPage('auditsettings',true,
  namedPanel('Data Retention',pickRow('Retention Days',numberField('setRetention',SETTINGS.retention,0,3650,false))),
  'saveAuditSettings()');
function saveAuditSettings(){
  saveSettings('auditsettings',{retention_days:Number(val('setRetention'))});
}

// The export is every row the search matches, not the page on screen, read
// whole, newest first by ID. Rows written after the export began are left
// out, so the reading does not chase its own requests.
const AUDIT_CSV=[['When','ts',a=>new Date(a.ts*1000).toISOString()],
  ['Method','method'],['Path','path'],['Status','status'],
  ['Operator','actor_email'],['Name','actor_name'],['Kind','actor_type'],
  ['Device','device_name'],['Device ID','device_id'],
  ['IP','ip'],['Connection','connection_id'],
  ['Payload','payload'],['ID','id']];

async function exportAudit(){
  try{
    const rows=(await readAll(`/audit`,'audit',
      {...narrowing('audit'),sort:'id',dir:'desc',ts_to:NOW(),resolve:true})).audit;
    const lines=[AUDIT_CSV.map(([label])=>label),
      ...rows.map(a=>AUDIT_CSV.map(([,key,show])=>show?show(a):a[key]))];
    const day=new Date().toISOString().slice(0,10);
    saveCsv(lines,`audit-${day}.csv`);
  }catch(e){fail(e)}
}

// A field is quoted where it has to be. One starting with = + - @ is a formula
// to a spreadsheet, and a path or a payload is whatever somebody sent, so it is
// written as text.
const csvField=v=>{
  let s=v==null?'':String(v);
  if(/^[=+\-@\t\r]/.test(s))s="'"+s;
  return /[",\r\n]/.test(s)?'"'+s.replace(/"/g,'""')+'"':s;
};

// With a byte order mark, so a spreadsheet reads it as UTF-8.
function saveCsv(lines,name){
  const blob=new Blob(['﻿'+lines.map(l=>l.map(csvField).join(',')).join('\r\n')+'\r\n'],{type:'text/csv;charset=utf-8'});
  const url=URL.createObjectURL(blob);
  const a=document.createElement('a');
  a.href=url;a.download=name;
  document.body.appendChild(a);a.click();a.remove();
  setTimeout(()=>URL.revokeObjectURL(url),10000);
}
