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

// WebMCP: an agent working in a browser reads the console's tools off the page
// it is on (webmcp.js), so there is nothing to add, and one row says where.
const WEBMCP_APPS={
  webmcp:{name:'All Agents',
    steps:['An agent\'s built-in browser, or a browser with an agent extension, signed in to this console'],
    note:['Tools','Read from the page itself, nothing to add. They act as the member signed in.'],
    codes:()=>[]},
};
const AGENT_APPS={...MCP_APPS,...WEBMCP_APPS};

S.agents=()=>{
  const rows=apps=>Object.entries(apps).map(([id,a])=>`<tr class="link" onclick="${open(id)}">
    <td>${esc(a.name)}</td></tr>`).join('');
  return page('',table(['MCP'],rows(MCP_APPS))+table(['WebMCP'],rows(WEBMCP_APPS)));
};

// What a row opens: the route through its menus, then the things pasted rather
// than clicked. Steps are written here, never taken from a record, so they may
// carry a link.
F.agents=id=>{
  const a=AGENT_APPS[id];if(!a)return'';
  return modal({title:esc(a.name),save:null,
    body:(a.steps||[]).map(step=>show('Where',step)).join('')
      +(a.note?show(a.note[0],esc(a.note[1])):'')
      +a.codes().map(([label,value])=>field(label,`<div class="code">${esc(value)}</div>`)).join('')});
};
