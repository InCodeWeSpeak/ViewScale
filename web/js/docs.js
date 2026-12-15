/* The Documentation section of the console, laid out as a docs site: the contents in the menu in groups that
   fold, and one topic beside them with its crumbs and an Open link to its
   page. The search above answers in a list of topics
   and sections. The topic is the second part of the address, #docs/policy, so
   a topic can be linked to; a section is scrolled to, since the address is
   the console's route. Each topic says what its page is for and what the page
   itself does not show, and ends with who may change it. A change to a page,
   a label or a permission is a change to its topic here. */

// [id, part, title, the console view it is about, body]. A body's links name
// another topic as #docs/<id>.
const DOCS=[
  ['getting-started','Start','Getting Started','',`
<h3 id="docs-getting-started-first">Your First Device</h3>
<ol>
  <li>Open <b>Devices</b> and press <b>Add</b> to get a six-digit code and the join page link.</li>
  <li>On the computer, open the join page and enter the code.</li>
  <li>Press <b>Connect</b> to control it.</li>
</ol>
<ul>
  <li><b>Temporary</b> (six digits): a temporary session, ending after 10 minutes if no one connects.</li>
  <li><b>Permanent</b> (nine digits, from the <b>Permanent Codes</b> tab of <b>Devices</b>): installs the ViewScale Daemon in the background. Needs administrator rights.</li>
</ul>
<p>The Device's <a href="#docs/policy"><b>Policy</b></a> decides what can be done on it.</p>`],
  ['devices','Devices','Devices','devices',`
<p>Devices are the computers and equipment you connect to, like a staff laptop, an office server or a network switch. The <b>Devices</b> page lists them one <b>Segment</b> at a time. Click a row to open its dialog, or press <b>Connect</b> to use it. <b>Add</b> makes a temporary code for the Segment you are on. <b>Action Devices</b> (the yellow table above the list) shows only when there is a temporary session or an invite.</p>
<h3 id="docs-devices-settings">Settings</h3>
<div class="tw"><table><thead><tr><th>Setting</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Personal Devices</td><td>Lets members install their own Devices without them showing in the general Device list. <b>Max Per Member</b> limits how many; 0 is no limit.</td></tr>
  <tr><td>Delete After Days Offline</td><td>Deletes installed Devices offline longer than this. 0 never deletes. Sessions and Jump Devices are kept.</td></tr>
</tbody></table></div>
<h3 id="docs-devices-segment">Segment</h3>
<p>Segments separate Devices into groups that members are given access to. For example, an IT team might have a Level 1 Segment for most staff and a Level 2 Segment for more trusted staff.</p>
<p class="perm">Every role (except Limited) can move a Device to another Segment based on their <b>Allowed Segments</b>.</p>
<h3 id="docs-devices-policy">Policy</h3>
<p>Policies decide what can be done on the Device, with separate rules for people and agents, such as screen view or shell access. Red means the Device has not picked up the latest change: it is offline, or <b>Policy Updates</b> is off at the computer.</p>
<p class="perm">Power Users and above can change a Device's Policy, if both its current and new Policy are in their <b>Assignable Policies</b>.</p>
<h3 id="docs-devices-group">Group</h3>
<p>Groups are labels that help you find Devices. For example, a Group for each company, office or department. They change no access.</p>
<p class="perm">Every role (except Limited) can change a Device's Group.</p>
<h3 id="docs-devices-personal">Personal</h3>
<p>Personal Devices are Devices that only you and people you invite can access. For example, your own home computer.</p>
<p class="notes"><b>Note:</b> Personal Devices are deleted when their owner leaves the team.</p>
<h3 id="docs-devices-instructions">Instructions</h3>
<p>Instructions are rules people and agents must agree to before using the Device. For example, "Do not restart this server during business hours." See <a href="#docs/instructions">Instructions</a>.</p>
<p class="perm">Power Users and above can write a Device's Instructions.</p>
<h3 id="docs-devices-notes">Notes</h3>
<p>Notes hold what is useful to know about a Device, like who uses it or what it runs. <b>Notes for People</b> are never shown to agents. <b>Notes for Agents</b> are given to agents when they connect, and agents add to them.</p>
<p class="perm">Every role (except Limited) can edit Notes for People. Power Users and above can edit Notes for Agents.</p>
<h3 id="docs-devices-info">Device Info</h3>
<div class="tw"><table><thead><tr><th>Field</th><th>What It Shows</th></tr></thead><tbody>
  <tr><td>Status</td><td>Online or offline. The ViewScale Daemon shows offline immediately on a clean disconnect (server shutdown), or after 3 minutes when its connection drops without closing (eg. server crash or abrupt network outage). Web, SSH and RDP show offline when their port stops answering, checked every minute.</td></tr>
  <tr><td>Accessed</td><td>The last time anyone connected, agents and API keys included.</td></tr>
  <tr><td>Mode</td><td><b>Session</b> or <b>Installed</b>.</td></tr>
  <tr><td>Account</td><td>The account the software runs as.</td></tr>
  <tr><td>OS, Hostname, Local IPs</td><td>Information the Device self-reported.</td></tr>
  <tr><td>Version</td><td>The ViewScale Daemon version.</td></tr>
</tbody></table></div>
<h3 id="docs-devices-jump">Connections and Jump Devices</h3>
<p>Connections are the ways a Device is reached. For example, a server might have the ViewScale Daemon and an SSH connection to its iLO. A Device is reached through the ViewScale Daemon, and any number of HTTP, HTTPS, SSH and RDP connections. Each of those goes through an installed Device on the same network, its <b>Jump Server</b>. A Device is online while any connection is. One Policy covers all of a Device's connections; give an iLO its own Device if it needs a stricter one.</p>
<p>A Jump Device is a Device without the ViewScale Daemon: a router, switch, NAS or server. Web and RDP open as its Screen, held to <b>Screen Control</b>. SSH opens as its Shell, held to <b>Commands</b>. A Web page or RDP desktop stays signed in and shared until <b>Clear session</b>.</p>
<p>RDP asks for a username (<code>user</code>, <code>DOMAIN\\user</code> or <code>user@domain</code>) and password. The password is used once and never stored. NTLM only; certificates are not checked.</p>
<p>Agents sign in to SSH and RDP with <code>sign_in_create</code>. Their password passes through the app server, used once and never stored.</p>
<p>A Device is a Jump Server only while its Policy's <b>Jump Server</b> is <b>Allow</b>.</p>
<p>On the Connect page, each connection is a button at the foot of the rail. <b>+</b> adds one. Double-click one, or press and hold on a phone, to rename, change or delete it.</p>
<p class="perm">Power Users and above can add Jump Devices and add, change or delete connections.</p>
<h3 id="docs-devices-ending">Ending a Device</h3>
<p>Ending a Device removes it from ViewScale. For example, when a laptop is retired or a support session is over. The Device's activity remains on the <b>Audit</b>, and its audit log stays locally.</p>
<div class="tw"><table><thead><tr><th>Button</th><th>What Happens</th></tr></thead><tbody>
  <tr><td>End</td><td>Ends a temporary session and deletes it.</td></tr>
  <tr><td>Remove</td><td>Uninstalls the software and deletes the Device. Removing a Jump Server deletes its Jump Devices.</td></tr>
</tbody></table></div>`],
  ['connect-page','Devices','Connect Page','',`
<p>The Connect page is where you use a Device: its screen, shell, files and chat. Press <b>Connect</b> on a Device to open it. The <a href="#docs/policy"><b>Policy</b></a> decides what you can use. Everything here is encrypted end to end. This page can be shown in another site's frame, such as a help desk ticket.</p>
<h3 id="docs-connect-page-screen">Screen</h3>
<p>The Screen shows the Device's desktop live, so you can watch or take control. The screen starts on open, with control where the Policy allows. <b>Control</b>, <b>Sound</b> and <b>Pause</b> are in the top bar. Turn <b>Control</b> off to only watch. If the Policy asks first, press <b>Control</b> to ask.</p>
<p>No picture? See <a href="#docs/troubleshooting">Troubleshooting</a>.</p>
<p class="notes"><b>Note:</b> switching to a different tab pauses the screen to save resources, and disconnects after 10 minutes. Turning on <b>Sound</b> keeps the session alive.</p>
<h3 id="docs-connect-page-shell">Shell</h3>
<p>The Shell runs commands on the Device without its desktop. For example, restarting a service or checking disk space. Press <b>Shell</b> to swap the screen for a command line: PowerShell on Windows, bash on Linux. One shell is shared by everyone connected, agents included. It stays signed in until someone types <code>exit</code>. On a Jump Device, <b>Clear session</b> signs it out for everyone.</p>
<h3 id="docs-connect-page-rail">Panels</h3>
<p>Panels are the tools beside the screen, opened from the rail.</p>
<div class="tw"><table><thead><tr><th>Panel</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Chat</td><td>Message the person at the computer.</td></tr>
  <tr><td>Files</td><td>Browse, upload and download files. Drag files in to upload.</td></tr>
  <tr><td>Tools</td><td>Shortcuts like Ctrl + Alt + Del. <b>Type</b> types text on the Device; <b>Copy from Device</b> pastes its clipboard into the box.</td></tr>
  <tr><td>Elevate</td><td>Run the Daemon as administrator to do admin-level tasks. Windows only.</td></tr>
  <tr><td>Pop Out</td><td>Pops out the screen in a window above other apps. Chrome and Edge only.</td></tr>
  <tr><td>Install</td><td>Permanently installs the ViewScale Daemon.</td></tr>
</tbody></table></div>
<p>The top bar shows who else is connected, <b>Details</b> with live metrics, <b>Invite</b> and <b>Clear session</b>. On a phone these are under <b>More</b>.</p>
<p class="perm">Every role (except Limited) can install a session.</p>
<h3 id="docs-connect-page-inviting">Inviting</h3>
<p>Inviting brings someone else onto a Device you are using. For example, a coworker who can fix the problem, or a vendor with no account. Press <b>Invite</b> to bring in a member, or copy a <b>Guest</b> link for someone without an account. A guest link expires on first join. Invites last while you stay connected; leave for more than a minute and they disconnect. <b>Remove</b>, in the Invite dialog or beside them in the People list, ends an invite and disconnects them.</p>
<p>A guest follows the Policy's rules for people and can open only this Device.</p>
<p class="perm">Anyone connected can invite a member, Limited included. Power Users and above can make guest links. Power Users and above can remove any invite, which disconnects whoever is on by it.</p>`],
  ['join-codes','Other Pages','Join Codes','',`
<p>Join codes add computers to ViewScale. Each code sets the Segment and Policy its Devices get.</p>
<div class="tw"><table><thead><tr><th>Kind</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Temporary</td><td>Six digits. One temporary session, expires on its first use, must be used within 15 minutes.</td></tr>
  <tr><td>Permanent</td><td>Nine digits. Unlimited installs and never expires automatically; <b>Revoke</b> manually expires it.</td></tr>
</tbody></table></div>
<p class="perm">Every role (except Limited) can make temporary codes. Power Users and above can make permanent codes. A code's Policy must be in your <b>Assignable Policies</b>.</p>`],
  ['groups','Other Pages','Groups','groups',`
<p>Groups are labels that help you find Devices. For example, a Group for each company, office or department. They change no access. Set a Device's Group on its <b>Details</b> tab.</p>
<p class="perm">Every role (except Limited) can make, change and delete Groups. Power Users and above can write a Group's Instructions.</p>`],
  ['segments','Other Pages','Segments','segments',`
<p>Segments separate Devices into groups that members are given access to. For example, an IT team might have a Level 1 Segment for most staff and a Level 2 Segment for more trusted staff. Every Device is in one. Members reach the Devices in their <b>Allowed Segments</b>.</p>
<p>Moving a Device keeps its Policy. A Segment with Devices in it cannot be deleted.</p>
<p class="perm">Only Owners and Admins can make, change or delete Segments.</p>`],
  ['policy','Other Pages','Policy','policy',`
<p>Policies decide what can be done on a Device, with separate rules for people and agents, such as screen view or shell access. For example, a Policy for servers that lets agents run commands, and one for staff laptops that asks the person first.</p>
<h3 id="docs-policy-settings">Settings</h3>
<p><b>Off</b> disables the capability. <b>Prompt</b> requires approval from a person at the Device. <b>Allow</b> works without requiring approval.</p>
<div class="tw"><table><thead><tr><th>Setting</th><th>What It Covers</th></tr></thead><tbody>
  <tr><td>Connect</td><td>Connecting to the Device.</td></tr>
  <tr><td>Commands</td><td>Running commands in the Shell.</td></tr>
  <tr><td>Screen View</td><td>Viewing the screen and hearing sound.</td></tr>
  <tr><td>Screen Control</td><td>Using the mouse, keyboard and clipboard. Never above Screen View.</td></tr>
  <tr><td>Files</td><td>Browsing, uploading, downloading and deleting files. People only.</td></tr>
  <tr><td>Elevate</td><td>Running the Daemon as administrator.*</td></tr>
  <tr><td>Jump Server</td><td>Reaching Jump Devices through this Device. Off or Allow only.</td></tr>
</tbody></table></div>
<p class="notes">* Elevate's <b>Prompt</b> is a Windows UAC prompt. <b>Allow</b> also takes an administrator's name and password.</p>
<h3 id="docs-policy-prompt">Prompt</h3>
<p>Prompt asks the person at the computer before anything happens. The person at the computer has one minute to answer. An allow approval lasts until everyone has left. People and agents are asked separately. <b>Stop allowing</b> on the Device's window takes every Allow back.</p>
<p class="perm">Only Owners and Admins can make and change Policies.</p>`],
  ['team','Other Pages','Team','members',`
<p>The Team is everyone who can sign in to ViewScale. Each member has a role and their own Allowed Segments, Allowed Devices and Assignable Policies. The <b>Team</b> page lists members and their roles. <b>Add</b> creates a member.</p>
<p class="notes"><b>Note:</b> nothing is emailed, so share the password with them yourself.</p>
<div class="tw"><table><thead><tr><th>Tab</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Allowed Segments</td><td>The Segments whose Devices they can access.</td></tr>
  <tr><td>Allowed Devices</td><td>Single Devices they can access, outside their Segments.</td></tr>
  <tr><td>Assignable Policies</td><td>The Policies they can assign to Devices. It does not change what they can access.</td></tr>
</tbody></table></div>
<p><b>Automatically Assign New</b> gives them every Segment or Policy made later. New members start with everything, except Limited members, who start with nothing.</p>
<p><b>Disable</b> stops a member from signing in. <b>Delete</b> removes a disabled member, with their personal Devices and temporary sessions.</p>
<p><b>Access</b>, on the <b>Details</b> tab, limits when a Power User, Operator or Limited member can sign in.</p>
<p>The <b>Sign-in</b> tab sets a new password and signs them out everywhere. <b>Reset</b> clears their 2FA.</p>
<p class="perm">Only Owners and Admins can add and change members.</p>
<h3 id="docs-team-signin">Sign-In Settings</h3>
<p>Sign-in settings decide how members sign in, on the <b>Settings</b> tab of <b>Team</b>: <b>Password</b>, <b>Single Sign-On</b> or <b>Identity-Aware Proxy</b>. At least one must stay on. Turning one off signs out everyone who used it.</p>
<p><b>Password</b> can require 2FA, with an authenticator app or an email code. Email codes need SMTP settings. <b>Send Test</b> checks them.</p>
<p><b>Single Sign-On</b> takes the provider's Issuer, Client ID and Client Secret. Register the <b>Redirect URI</b> shown with the provider.</p>
<p><b>Identity-Aware Proxy</b> signs members in through a proxy such as Cloudflare Access or Google IAP. Pick the <b>Provider</b>, then add its <b>Audience</b>. Members must be added first.</p>
<p class="notes"><b>Note:</b> if nobody can sign in, delete all users in the <code>users</code> table with SQL, then restart. The Owner is made again from <code>OWNER_EMAIL</code> and <code>OWNER_PASSWORD</code>.</p>
<p class="perm">Only the Owner can change sign-in settings. Admins can read them.</p>
<h3 id="docs-team-roles">Roles</h3>
<p>Roles decide what a member can manage. For example, an Operator can connect and make temporary codes, while an Admin manages the whole team. What a member can access is set by their Allowed Segments and Allowed Devices, not their role.</p>
<div class="tw"><table class="matrix">
  <thead><tr><th></th><th>Owner</th><th>Admin</th><th>Power User</th><th>Operator</th><th>Limited</th></tr></thead>
  <tbody>
    <tr><td>Access Devices</td><td colspan="5">Allowed Segments and Allowed Devices</td></tr>
    <tr><td>Connect to Devices</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td></tr>
    <tr><td>Rename, remove Devices</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Install a session</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Temporary join codes and Groups</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Set a Device's Segment</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Set a Device's Policy</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Permanent join codes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Make, change and delete Segments and Policies</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>View and edit Members, Connections, Settings and Audit</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Change sign-in settings and transfer ownership</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
  </tbody>
</table></div>
<p>To transfer ownership, set a member's <b>Role</b> to <b>Owner</b>.</p>`],
  ['connections','Other Pages','Connections','sessions',`
<p>Connections are everyone signed in right now. For example, a member on their laptop, or an agent using an API key. The <b>Connections</b> tab of <b>Team</b> lists them. <b>Revoke</b> signs one out immediately.</p>
<p>Your own connections are on your <b>Profile</b>. <b>Sign Out Everywhere</b> signs out all of them.</p>
<p class="perm">Only Owners and Admins can see this tab. Admins cannot revoke the Owner.</p>`],
  ['audit','Other Pages','Audit','audit',`
<p>The Audit is a record of every request: who, when and on which Device. For example, who opened a Device's shell last Tuesday. <b>Export</b> downloads it. Each Device's own activity is also on its <b>Audit</b> tab.</p>
<p><b>Retention Days</b>, on the <b>Settings</b> tab, sets how long records are kept. 0 keeps them forever.</p>
<p class="perm">Only Owners and Admins can see this page. Other roles can see a Device's Audit tab, without IP addresses.</p>`],
  ['agents','Other Pages','Agents','agents',`
<p>Agents are AI apps that use your Devices for you. For example, asking Claude to check why a server is slow. The <b>Agents</b> page shows how to connect an AI app, like Claude or ChatGPT. Use <b>MCP</b> for AI apps, or <b>WebMCP</b> for an agent working in your browser.</p>
<p>An agent signs in as you and can access the same Devices you can. The <b>Agents</b> tab of a Policy sets what it can do. It must read the Device's <a href="#docs/instructions">Instructions for Agents</a> before connecting.</p>
<p class="notes"><b>Note:</b> MCP is encrypted only in transit. WebMCP is encrypted end to end. See <a href="#docs/security">Security Model</a>.</p>
<p class="perm">Agents can never change sign-in settings or transfer ownership.</p>`],
  ['instructions','Reference','Instructions','',`
<p>Instructions are rules people and agents must agree to before using a Device. For example, "Ask before restarting anything." Write them for the whole organization, or for a Segment, Policy, Group or Device. Each has a version for <b>People</b> and one for <b>Agents</b>.</p>
<p>People must accept theirs before a Device opens, once per browser. Agents must read theirs before connecting, and again after an hour or when they change.</p>
<p class="perm">Power Users and above can write Instructions for Groups and Devices. Only Owners and Admins can write them for the organization, Segments and Policies.</p>`],
  ['security','Reference','Security Model','',`
<p>The Security Model is how ViewScale keeps your Devices and their traffic private. Devices only connect out to ViewScale. Nothing listens for connections on a Device, and Devices never connect to each other.</p>
<div class="tw"><table><thead><tr><th>Traffic</th><th>Encrypted End to End</th></tr></thead><tbody>
  <tr><td>Screen, keys, clipboard, chat, files</td><td>Yes</td></tr>
  <tr><td>The Shell</td><td>Yes</td></tr>
  <tr><td>Agents over WebMCP</td><td>Yes</td></tr>
  <tr><td>Agents over MCP</td><td class="no">No, only in transit</td></tr>
  <tr><td>Policies, members, sign-ins, Audit</td><td class="no">No, stored on the app server</td></tr>
</tbody></table></div>
<div class="callout warn"><b>Warning</b>Your AI provider sees what its agent does. For full privacy, run your own model.</div>`],
  ['platforms','Reference','Platforms','',`
<p>Platforms are the operating systems ViewScale runs on, and what works on each.</p>
<div class="tw"><table class="matrix">
  <thead><tr><th></th><th>Screen</th><th>Input</th><th>Clipboard</th><th>Sign-In Screen</th></tr></thead>
  <tbody>
    <tr><td>Windows</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes*</td></tr>
    <tr><td>Linux, Xorg</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes*</td></tr>
    <tr><td>Linux, GNOME Wayland</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Linux, Hyprland and Sway</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
  </tbody>
</table></div>
<p class="notes">* Permanent Devices only.</p>
<p class="notes"><b>Note:</b> on Wayland, the screen is blank while nobody is signed in or the screen is locked. Keep unattended Devices from locking.</p>
<h3 id="docs-platforms-linux">Joining on Linux</h3>
<p>Run the join command without <code>sudo</code>. A temporary session runs as that account. To install it later, run the command as root instead. Permanent codes ask for root themselves.</p>
<p class="notes"><b>Note:</b> Elevate is Windows only.</p>`],
  ['troubleshooting','Reference','Troubleshooting','',`
<p>Troubleshooting lists what the Connect page says when something is wrong, and how to fix it.</p>
<div class="tw"><table><thead><tr><th>Status</th><th>What It Means</th><th>What to Do</th></tr></thead><tbody>
  <tr><td>Offline.</td><td>The Device is not connected.</td><td>Turn it on and connect it to the internet.</td></tr>
  <tr><td>Approval unavailable: no user is signed in.</td><td>Nobody is signed in at the Device to approve.</td><td>Sign in at the Device.</td></tr>
  <tr><td>Display is asleep.</td><td>The display is off.</td><td>Wake the display.</td></tr>
  <tr><td>User refused. / User did not respond.</td><td>The person at the Device denied it, or did not answer.</td><td>Press <b>Play</b> to ask again.</td></tr>
  <tr><td>Waiting for approval…</td><td>The Policy requires approval.</td><td>Wait up to a minute.</td></tr>
  <tr><td>Not allowed by Policy: person_connect is off.</td><td>The Policy has this capability off.</td><td>Change the Policy.</td></tr>
  <tr><td>View only</td><td>Control is off, or was not approved.</td><td>Press <b>Control</b>, or change <b>Screen Control</b>.</td></tr>
  <tr><td>Expired or unknown.</td><td>The join code is used up or wrong.</td><td>Make a new code.</td></tr>
  <tr><td>Install requires root.</td><td>The Linux session is not running as root.</td><td>End it and rerun the join command as root.</td></tr>
</tbody></table></div>`],
  ['api','Reference','API','',`
<p>The API lets your own scripts and tools do anything the console does. For example, listing offline Devices every morning. Make a key on the <b>API Keys</b> tab of your <b>Profile</b>. It is shown only once.</p>
<pre><code>curl -H "Authorization: Bearer &lt;key&gt;" \\
https://&lt;your host&gt;/api/devices</code></pre>
<p>A key acts as you, with your role. <b>Revoke</b> stops a key. Changing your password stops all of them.</p>`],
  ['about','Reference','About','',`
<p>Remote access for people and AI agents, under Policies you set.</p>
<div class="rows">
  <div class="r"><span class="m">Release</span><span class="row right" id="aboutRelease">-</span></div>
  <div class="r"><span class="m">Device Builds</span><span class="row right" id="aboutBuilds">-</span></div>
  <div class="r"><span class="m">Made By</span><span class="row right"><a class="link" href="https://incodewespeak.com">InCodeWeSpeak®</a></span></div>
</div>
<h3 id="open-source">Open-Source Software</h3>
<p>ViewScale is free software under the GNU Affero General Public License, version 3. Whoever runs a changed copy for others must offer them its source.</p>
<p>The ViewScale Daemon is built with:</p>
<ul>
  <li>Go - BSD 3-Clause</li>
  <li>Pion WebRTC and its libraries (ICE, DTLS, SCTP, STUN, SDP, RTP, mDNS and others) - MIT</li>
  <li>golang.org/x/crypto, net, sys and time - BSD 3-Clause</li>
  <li>google/uuid and wlynxg/anet - BSD 3-Clause</li>
  <li>xterm.js and its fit addon, on the Connect page - MIT</li>
  <li>On Linux: jezek/xgb - BSD 3-Clause; godbus/dbus - BSD 2-Clause; and the computer's own PipeWire library - MIT</li>
</ul>
<p>Some icons are drawn after <a class="link" href="https://feathericons.com">Feather</a> (MIT) and <a class="link" href="https://lucide.dev">Lucide</a> (ISC). The full licence of each, with its exact version, is in <a class="link" href="/licenses.txt">licenses.txt</a>.</p>
<h3 id="trademarks">Trademarks</h3>
<p>InCodeWeSpeak® is a registered trademark of its owner. Windows and Microsoft are trademarks of Microsoft Corporation; Apple is a trademark of Apple Inc.; Google is a trademark of Google LLC; Linux® is the registered trademark of Linus Torvalds. Their use here names what ViewScale works with, and implies no endorsement.</p>`],
];

let DOCS_SHOWN='',DOCS_SEL=0,DOCS_HITS=[];
const DOCS_FOLDED=new Set();
const docsChev='<svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M3 4.5l3 3 3-3"/></svg>';

// What the search looks through: each topic whole, and each of its sections
// on its own, so a hit lands on the section that holds it.
const DOCS_INDEX=DOCS.flatMap(([id,part,title,,body])=>{
  const text=html=>html.replace(/<[^>]+>/g,' ').replace(/\s+/g,' ').trim();
  const out=[{topic:id,at:'',title,part,text:text(title+' '+body)}];
  body.split(/(?=<h3 id=")/).slice(1).forEach(chunk=>{
    const m=chunk.match(/^<h3 id="([^"]+)">(.*?)<\/h3>/);
    if(m)out.push({topic:id,at:m[1],title:text(m[2]),part:title,text:text(chunk)});
  });
  return out;
});

// The Open link beside a topic's crumbs, where the page it is about is one this
// member is shown.
const docsOpens=view=>view&&!(ADMIN_ONLY.includes(view)&&!can.admin());

function docsFold(part){
  DOCS_FOLDED.has(part)?DOCS_FOLDED.delete(part):DOCS_FOLDED.add(part);
  const g=document.querySelector(`.dgroup[data-part="${CSS.escape(part)}"]`);
  if(g){g.classList.toggle('folded',DOCS_FOLDED.has(part));g.querySelector('button').setAttribute('aria-expanded',!DOCS_FOLDED.has(part))}
}

// A section inside the topic is scrolled to rather than put in the address:
// the address is the console's route.
function docsTo(id){
  const el=document.getElementById(id);
  if(el)el.scrollIntoView({block:'start',behavior:matchMedia('(prefers-reduced-motion:reduce)').matches?'auto':'smooth'});
  return false;
}

function docsSnippet(text,w){
  const i=text.toLowerCase().indexOf(w);
  if(i<0)return esc(text.slice(0,90));
  const s=Math.max(0,i-30),part=text.slice(s,s+100),j=part.toLowerCase().indexOf(w);
  return (s?'…':'')+esc(part.slice(0,j))+'<mark>'+esc(part.slice(j,j+w.length))+'</mark>'+esc(part.slice(j+w.length));
}
function docsSearch(q){
  const res=document.getElementById('docsResults');
  if(!res)return;
  const words=q.toLowerCase().split(/\s+/).filter(Boolean);
  if(!words.length){res.hidden=true;return}
  DOCS_HITS=DOCS_INDEX.map(e=>{
    const t=e.text.toLowerCase(),ti=e.title.toLowerCase();
    if(!words.every(w=>t.includes(w)))return null;
    return {e,score:words.reduce((n,w)=>n+(ti.includes(w)?10:0)+t.split(w).length-1,0)};
  }).filter(Boolean).sort((a,b)=>b.score-a.score).slice(0,8);
  DOCS_SEL=0;
  res.innerHTML=DOCS_HITS.length?DOCS_HITS.map(({e},i)=>
    `<a href="${addressOf('docs/'+e.topic)}" role="option" class="${i===0?'on':''}" onclick="return docsPick(${i})">
      <span class="rt">${esc(e.title)}</span> <span class="rp">${esc(e.part)}</span>
      <span class="rs">${docsSnippet(e.text,words[0])}</span></a>`).join('')
    :'<div class="none">Nothing matches.</div>';
  res.hidden=false;
}
function docsPick(i){
  const hit=DOCS_HITS[i];
  if(!hit)return false;
  const res=document.getElementById('docsResults');
  if(res)res.hidden=true;
  const q=document.getElementById('search-docs');
  if(q)q.blur();
  if(routePath().split('?')[0]!=='docs/'+hit.e.topic)goTo('docs/'+hit.e.topic);
  if(hit.e.at)setTimeout(()=>docsTo(hit.e.at),50);
  return false;
}
function docsKey(e){
  const links=[...document.querySelectorAll('#docsResults a')];
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){
    if(!links.length)return;
    e.preventDefault();
    DOCS_SEL=(DOCS_SEL+(e.key==='ArrowDown'?1:links.length-1))%links.length;
    links.forEach((a,i)=>a.classList.toggle('on',i===DOCS_SEL));
  }else if(e.key==='Enter'&&links.length){e.preventDefault();docsPick(DOCS_SEL)}
  else if(e.key==='Escape'){document.getElementById('docsResults').hidden=true;e.target.blur()}
}
document.addEventListener('click',e=>{
  if(e.target.closest&&!e.target.closest('.dsearch')){const r=document.getElementById('docsResults');if(r)r.hidden=true}
});
// "/" reaches the search from anywhere on the page, as on any docs site.
document.addEventListener('keydown',e=>{
  if(e.key!=='/'||e.target.matches('input,textarea,select,[contenteditable]'))return;
  const q=document.getElementById('search-docs');
  if(q){e.preventDefault();q.focus();q.select()}
});

// A topic's links are written #docs/<topic>; drawn, they are addresses.
const docsLinked=body=>body.replace(/href="#(docs\/[^"]*)"/g,(_,route)=>`href="${addressOf(route)}"`);

// About's release is the one the Devices take, read from the manifest
// they update from.
const ABOUT_PLATFORMS={'windows-amd64':'Windows x64','windows-arm64':'Windows ARM64','linux-amd64':'Linux x64','linux-arm64':'Linux ARM64'};
function aboutRelease(){
  fetch('/api/daemon/downloads/manifest.json',{cache:'no-store'}).then(r=>r.json()).then(m=>{
    const set=(id,text)=>{const el=document.getElementById(id);if(el)el.textContent=text};
    set('aboutRelease',m.version||'-');
    set('aboutBuilds',Object.keys(m.builds||{}).map(k=>ABOUT_PLATFORMS[k]||k).join(', ')||'-');
  }).catch(()=>{});
}

S.docs=()=>{
  const want=routePath().split('?')[0].split('/')[1];
  const topic=DOCS.find(d=>d[0]===want)||DOCS[0];
  const [id,part,title,view,body]=topic;
  // Another topic starts at its top, not where the last one was scrolled.
  if(DOCS_SHOWN&&DOCS_SHOWN!==id)setTimeout(()=>window.scrollTo(0,0));
  DOCS_SHOWN=id;
  if(id==='about')setTimeout(aboutRelease);
  const parts=[...new Set(DOCS.map(d=>d[1]))];
  const nav=parts.map(p=>{
    const open=!DOCS_FOLDED.has(p)||p===part;
    if(p===part)DOCS_FOLDED.delete(p);
    return `<div class="dgroup${open?'':' folded'}" data-part="${esc(p)}">
      <button type="button" aria-expanded="${open}" onclick="docsFold(${esc(JSON.stringify(p))})"><span>${esc(p)}</span>${docsChev}</button>
      <ul>${DOCS.filter(d=>d[1]===p).map(([did,,dtitle])=>
        `<li><a href="${addressOf('docs/'+did)}"${did===id?' aria-current="page"':''}>${esc(dtitle)}</a></li>`).join('')}</ul></div>`;
  }).join('');
  return page(`<div class="dsearch">
      <input id="search-docs" type="text" placeholder="Search" aria-label="Search the documentation" autocomplete="off"
        oninput="docsSearch(this.value)" onfocus="if(this.value)docsSearch(this.value)" onkeydown="docsKey(event)">
      <kbd>/</kbd>
      <div class="dresults" id="docsResults" role="listbox" hidden></div>
    </div>`,
    `<div class="docs">
      <article>
        <div class="dcrumbs">${esc(part)}  /  ${esc(title)}${docsOpens(view)?`<a class="link" href="${addressOf(view)}">Open</a>`:''}</div>
        <h2>${esc(title)}</h2>
        ${docsLinked(body)}
      </article>
    </div>`,
    `<div class="dside" role="navigation" aria-label="Contents">${nav}</div>`);
};
