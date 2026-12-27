// WebMCP: what an agent working in this browser may do on these pages, said in
// the page's own terms rather than worked out from its buttons.
//
// On the console each tool is what a person does there, as the person signed
// in. On the Connect page each tool that reaches the Device is the ask an
// agent makes through the app server (MCP), sent on the page's own sealed
// channel and said as an agent's: the Device holds it to the Policy's agent
// levels, asks for it as for an agent, and logs it as the agent, and the app
// server never reads it. The tools that change a computer are marked
// consequential, so a browser asks before running them.
//
// The draft puts the API on document.modelContext; earlier builds had it on
// navigator. A browser with neither gets nothing from this file.
(()=>{
  const mc=document.modelContext||navigator.modelContext;
  if(!mc||typeof mc.registerTool!=='function')return;

  const tool=(name,description,properties,run,annotations={},required=[])=>{
    Promise.resolve(mc.registerTool({
      name,description,annotations,
      inputSchema:{type:'object',properties,required},
      // The draft hands back the result as a string, so the answer is JSON.
      execute:async input=>{
        try{return JSON.stringify(await run(input||{}))}
        catch(e){return JSON.stringify({error:String(e&&e.message||e)})}
      },
    })).catch(()=>{});
  };
  const read={readOnlyHint:true};
  const acts={consequentialHint:true};

  // ---- the console: its Devices and its pages ----
  if(typeof SECTIONS!=='undefined'){
    const pages=Object.keys(SECTIONS);
    tool('show_page','Show one of the console\'s pages.',
      {page:{type:'string',enum:pages}},
      ({page})=>{
        if(!pages.includes(page))throw new Error('Unknown page: '+page+'.');
        goTo(page);
        return {shown:page};
      },read,['page']);

    tool('list_devices','The Devices: id, name, hostname, OS, each connection with its protocol and status, and whether it is installed or a temporary session. Narrowed by a search when one is given.',
      {search:{type:'string',description:'Words in the name, hostname or Group.'}},
      async({search})=>{
        const r=await readAll(`/devices`,'devices',{...(search?{q:search}:{})});
        return (r.devices||[]).map(asDevice).map(m=>({id:m.id,name:m.name,hostname:m.host,os:m.osn,
          connections:m.connections.map(c=>({id:c.id,name:c.name,protocol:c.protocol,status:c.status})),
          mode:m.installed?'installed':'session',version:m.ver}));
      },read);

    tool('open_device','Open a Device\'s Connect page: its screen, chat, terminal and files.',
      {device_id:{type:'string'}},
      ({device_id})=>{
        if(!/^[a-z0-9_]+$/.test(String(device_id)))throw new Error('device_id must be a Device id.');
        location.href=`/connect/${encodeURIComponent(device_id)}`;
        return {opened:device_id};
      },read,['device_id']);

    tool('create_join_code','Make a join code a computer joins with, into a Segment, the one named or the one the Devices page is on, on the Policy named: below Admin, one you are given. A temporary code works once, within fifteen minutes; a permanent one until it is deleted.',
      {kind:{type:'string',enum:['temporary','permanent']},segment_id:{type:'string'},policy_id:{type:'string'}},
      async({kind,segment_id,policy_id})=>{
        const segment=segment_id||(typeof devicesSegment==='function'?devicesSegment():'')||undefined;
        const c=await api(`/join-codes`,{method:'POST',body:{kind:kind||'temporary',segment_id:segment,policy_id:policy_id||undefined}});
        return {code:c.code,kind:c.kind,join:`${location.origin}/join?code=${encodeURIComponent(c.code)}`};
      },acts,['policy_id']);
  }

  // ---- the Connect page: one Device, on its sealed channel ----
  if(typeof DEVICE_ID!=='undefined'&&typeof linkOpen==='function'){
    const panels=Object.keys(PANELS).filter(p=>p!=='more');
    const ready=()=>linkOpen()?null:linkWord();

    tool('device_status','This Device as the page has it: name, OS, the connection open and its status, how the channel travels, the screen, and who else is on it.',
      {},
      ()=>{
        const n=DEVICE||{};
        return {id:DEVICE_ID,name:n.name,os:n.osn,connection:n.connection?n.connection.name:'',status:n.status,mode:n.installed?'installed':'session',
          channel:linkOpen()?routeOf(LINK):(LINK_STATE||'closed'),screen:screenState(),
          elevated:Boolean(ELEVATED||n.runAs==='system'),people:linkOpen()?peopleRows():[]};
      },read);

    tool('open_panel','Open one of the panels beside the screen.',
      {panel:{type:'string',enum:panels}},
      ({panel})=>{
        if(!panels.includes(panel))throw new Error('Unknown panel: '+panel+'.');
        if(CONNECT_OVERLAY!==panel)connectPanel(panel);
        return {open:panel};
      },read,['panel']);

    // What an agent does on this Device goes on the page's own sealed channel
    // as the asks an agent makes through the app server, said as an agent's:
    // the Device holds them to the Policy's agent levels, asks the person at
    // the computer as it asks for an agent, and logs them as the agent.
    const ask=(method,params)=>{
      const why=ready();if(why)throw new Error(why);
      return linkCall(method,params||{},'agent');
    };
    const text=v=>String(v??'');

    tool('chat_list','chat.list: what has been said in the chat since the last chat_list.',
      {},()=>ask('chat.list'),read);
    tool('chat_create','chat.create: a line in the chat, to whoever is at this computer and everybody on it.',
      {text:{type:'string'}},({text:t})=>ask('chat.create',{text:text(t)}),{},['text']);
    tool('terminal_run','terminal.run: command into the Device\'s one shared shell, then its output and exit_code once it ends. Waits up to 20 seconds; still running, answers running true with the output so far, and terminal_read and terminal_type take over.',
      {command:{type:'string'}},({command})=>ask('terminal.run',{command:text(command)}),acts,['command']);
    tool('terminal_type','terminal.type: text, then key, into the Device\'s one shared shell. Answers at once; terminal_read shows the result. key: ctrl+a to ctrl+z, esc, tab, enter, backspace, delete, up, down, left, right, home, end, pageup, pagedown.',
      {text:{type:'string'},key:{type:'string'},enter:{type:'boolean'}},
      ({text:t,key,enter})=>ask('terminal.type',{text:text(t),key:text(key),enter:enter??!key}),acts);
    tool('terminal_read','terminal.read: the Shell\'s screen as text.',
      {},()=>ask('terminal.read'),read);
    tool('files_read','files.read: read lines of a text file (1-indexed, inclusive, up to 500 lines / 64 KiB).',
      {path:{type:'string'},start_line:{type:'number'},end_line:{type:'number'}},
      ({path,start_line,end_line})=>ask('files.read',{path:text(path),...(start_line!=null?{start_line:Number(start_line)}:{}),...(end_line!=null?{end_line:Number(end_line)}:{})}),read,['path']);
    tool('files_update','files.update: exact search-and-replace in a text file.',
      {path:{type:'string'},target:{type:'string'},replacement:{type:'string'},all:{type:'boolean'}},
      ({path,target,replacement,all})=>ask('files.update',{path:text(path),target:text(target),replacement:text(replacement),all:Boolean(all)}),acts,['path','target','replacement']);
    tool('files_create','files.create: create or overwrite a text file (at most 512 KiB).',
      {path:{type:'string'},content:{type:'string'},overwrite:{type:'boolean'}},
      ({path,content,overwrite})=>ask('files.create',{path:text(path),content:text(content),overwrite:Boolean(overwrite)}),acts,['path','content']);
    tool('screen_read','screen.read: visible UI elements on the screen as structured text with normalized 0..1 center coordinates (x, y) for screen_use.',
      {},()=>ask('screen.read'),read);
    tool('screen_view','screen.view: the whole screen at its own size, image/jpeg in base64.',
      {},()=>ask('screen.view'),read);
    tool('screen_use','screen.use: pointer and keyboard events in order, then the updated screen_read elements (or ok when accessibility is unavailable).',
      {actions:{type:'array',items:{type:'object'}}},
      ({actions})=>ask('screen.use',{actions:actions||[]}),acts,['actions']);
    tool('screens_list','screens.list: the Device\'s screens and the one shown.',
      {},()=>ask('screens.list'),read);
    tool('screens_update','screens.update: the screen shown, for everybody watching.',
      {chosen:{type:'string'}},({chosen})=>ask('screens.update',{chosen:text(chosen)}),acts,['chosen']);
    tool('elevation_create','elevation.create: a temporary session raised to administrator; the computer asks whoever is at it, on its secure desktop.',
      {},()=>ask('elevation.create',{mode:'prompt'}),acts);
    tool('elevation_delete','elevation.delete: the raised session ended.',
      {},()=>ask('elevation.delete'),acts);

    tool('end_session','End this Device\'s session, or remove an installed Device: it is deleted and takes itself off the computer. The person at this page is asked first.',
      {},
      ()=>{removeHere();return {asked:true}},acts);
  }
})();
