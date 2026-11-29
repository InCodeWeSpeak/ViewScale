// WebMCP: what an agent working in this browser may do on these pages, said in
// the page's own terms rather than worked out from its buttons.
//
// Each tool is an action a person takes here, done through the same function
// the button calls, as the person signed in: the role, the Policy and the
// Device's own switches decide exactly as they do for a click, and nothing
// here reaches past what the page itself can do. The tools that change a
// computer are marked consequential, so a browser asks before running them.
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
  // Whatever the Device answers arrives on the channel after the ask, so a
  // tool that reads it back waits for it, up to a limit.
  const until=(ok,ms=10000)=>new Promise(done=>{
    const t0=Date.now();
    const tick=()=>ok()||Date.now()-t0>ms?done(ok()):setTimeout(tick,100);
    tick();
  });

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

    tool('read_chat','What has been said in this Device\'s chat since the page opened, oldest first.',
      {},
      ()=>CHAT_LINES.map(m=>({at:m.at,side:m.side,who:chatWho(m,(DEVICE||{}).name),text:m.text})),read);

    tool('say','Say something in the chat to whoever is at this computer.',
      {text:{type:'string'}},
      async({text})=>{
        const why=ready();if(why)throw new Error(why);
        if(!String(text||'').trim())throw new Error('text is required.');
        // A refusal is the Device's reply, and the tool's error.
        await linkCall('chat.create',{text:String(text)});
        return {said:true};
      },{},['text']);

    tool('type_terminal','Type into the Shell of this computer: the one shell everybody on it shares, shown in the Shell. enter presses Return after the text, true unless false. Answers at once; read_terminal shows what it did.',
      {text:{type:'string'},enter:{type:'boolean'}},
      async({text,enter})=>{
        const why=ready();if(why)throw new Error(why);
        if(DEVICE&&!DEVICE.protocol&&MODE!=='terminal')setMode('terminal');
        if(!await until(()=>SESSION.on,10000))throw new Error(SESSION.note||'Shell did not open within 10 seconds.');
        linkPut(false,FRAME_SESSION,enc.encode(String(text||'')+(enter===false?'':String.fromCharCode(13))));
        return {typed:true};
      },acts,['text']);

    tool('read_terminal','What the Shell shows now, as text. Read again for more.',
      {},
      ()=>({text:sessionText().slice(-20000)}),read);

    tool('list_files','What is in a folder on this computer, as the Files panel lists it. An empty path is the top.',
      {path:{type:'string'}},
      async({path})=>{
        const why=ready();if(why)throw new Error(why);
        if(CONNECT_OVERLAY!=='files')connectPanel('files');
        filesGo(String(path||''));
        await until(()=>!FILES_BUSY);
        return {at:FILES_AT,entries:FILES_LIST,note:FILES_NOTE||undefined};
      },read);

    tool('watch_screen','Start or pause the picture of this computer\'s screen on the page.',
      {on:{type:'boolean'}},
      ({on})=>{
        const live=['live','connecting'].includes(screenState());
        if(Boolean(on)!==live)screenToggle();
        return {screen:screenState()};
      },read,['on']);

    tool('type_text','Type text on this computer, as if at its keyboard. Needs the screen on and Control taken.',
      {text:{type:'string'}},
      ({text})=>{
        if(!toolsReady())throw new Error('Screen must be on with Control taken.');
        typeOut(String(text||''));
        return {typed:String(text||'').length};
      },acts,['text']);

    tool('press_keys','Press a key combination on this computer. Needs the screen on and Control taken.',
      {keys:{type:'string',enum:HOTKEYS.map(([k])=>k)}},
      ({keys})=>{
        if(!toolsReady())throw new Error('Screen must be on with Control taken.');
        sendHotkey(keys);
        return {pressed:keys};
      },acts,['keys']);

    tool('elevate','Raise this temporary session to administrator: the computer asks whoever is at it, on its secure desktop.',
      {},
      ()=>{
        const why=ready();if(why)throw new Error(why);
        ELEVATE_HOW='prompt';
        elevateDevice();
        return {asked:true};
      },acts);

    tool('end_session','End this Device\'s session, or remove an installed Device: it is deleted and takes itself off the computer. The person at this page is asked first.',
      {},
      ()=>{removeHere();return {asked:true}},acts);
  }
})();
