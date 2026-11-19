/* The Agents section of the console. */


// Five ways in, all to the one address.
const mcpUrl=()=>`${location.origin}/api/mcp`;
const mcpName=()=>'viewscale';
const MCP_APPS={
  claude:{name:'Claude',
    steps:['Settings → Connectors → Add custom connector'],
    codes:()=>[['Address',mcpUrl()]]},
  code:{name:'Claude Code',
    codes:()=>[['Command',`claude mcp add --transport http ${mcpName()} ${mcpUrl()}`]]},
  chatgpt:{name:'ChatGPT',
    steps:['Settings → Connectors → Developer mode → Create'],
    codes:()=>[['Address',mcpUrl()]]},
  copilot:{name:'Microsoft Copilot',
    steps:['Copilot Studio: your agent → Tools → Add tool → Model Context Protocol'],
    note:['Authentication','OAuth 2.0, Dynamic discovery'],
    codes:()=>[['Address',mcpUrl()]]},
  other:{name:'Other',
    steps:['Add this to its MCP config'],
    codes:()=>[['Config',`{ "mcpServers": { "${mcpName()}": { "url": "${mcpUrl()}" } } }`]]},
};

S.agents=()=>page('',
  table(['Agent'],Object.entries(MCP_APPS).map(([id,a])=>`<tr class="link" onclick="${open(id)}">
    <td>${esc(a.name)}</td></tr>`).join('')));

// What a row opens: the route through its menus, then the things pasted rather
// than clicked. Steps are written here, never taken from a record, so they may
// carry a link.
F.agents=id=>{
  const a=MCP_APPS[id];if(!a)return'';
  return modal({title:esc(a.name),save:null,
    body:(a.steps||[]).map(step=>show('Where',step)).join('')
      +(a.note?show(a.note[0],esc(a.note[1])):'')
      +a.codes().map(([label,value])=>field(label,`<div class="code">${esc(value)}</div>`)).join('')});
};
