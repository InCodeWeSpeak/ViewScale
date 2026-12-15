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
  <li>Open <b>Devices</b> and press <b>Add</b>. A six-digit code and the join page link will be displayed.</li>
  <li>On the computer you want to control, open a web browser and visit the join page. Enter the code and follow the instructions.</li>
  <li>Press <b>Connect</b> in the dialog to remotely control the Device.</li>
</ol>
<p>The code decides how the Device runs:</p>
<ul>
  <li><b>Temporary</b> (six digits): a temporary session, while the ViewScale Machine software is running. It is in the Segment the code was made for, listed in the yellow table on <b>Devices</b> rather than in the list. It ends after 10 minutes with nobody connected. Press <b>Install</b> on its Connect page to keep it.</li>
  <li><b>Permanent</b> (nine digits, from the <b>Permanent Codes</b> tab of <b>Devices</b>): installs the ViewScale Machine software in the background, straight into the code's Segment. Needs an administrator.</li>
</ul>
<p>The Device's <a href="#docs/policy"><b>Policy</b></a> decides what can be done on it.</p>`],
  ['devices','Devices','Devices','devices',`
<p>The <b>Devices</b> page lists every Device, one <b>Segment</b> at a time. Click a Device's row to open its dialog and change the settings below. The page opens on the Segment you last looked at in this browser, or else the first one. <b>Add</b> makes a temporary code for the Segment shown, on the <b>Policy</b> you choose; it starts on the one you last chose in this browser, and choosing another makes a new code. The computer that joins with it is a temporary session, listed in the yellow table until it is installed. Search also matches a personal Device's owner, by name or email.</p>
<p>The yellow table above the list holds what you reach for now: Devices shared with you from any Segment while whoever invited you is connected, and the temporary sessions in the Segment shown. <b>Decline</b> on an invite ends it for you; <b>End</b> on a session ends it. See <a href="#docs/connect-page">Inviting</a>.</p>
<p>The <b>Personal</b> tab lists your own personal Devices.</p>
<h3 id="docs-devices-settings">Settings</h3>
<p>The <b>Settings</b> tab holds these, for every Device:</p>
<div class="tw"><table><thead><tr><th>Setting</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Personal Devices</td><td><b>Enabled</b> lets members install Devices of their own. <b>Max Per Member</b> is how many each may have; 0 is no limit.</td></tr>
  <tr><td>Delete After Days Offline</td><td>An installed Device offline longer than this is deleted; its activity stays on the <b>Audit</b>. 0 never deletes one. Temporary sessions and <b>Jump Devices</b> are never deleted this way.</td></tr>
</tbody></table></div>
<p>Both happen the next time the Devices are listed.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can see this tab.</p>
<h3 id="docs-devices-policy">Policy</h3>
<p>The <b>Policy</b> decides what can be done on the Device, like viewing the screen, taking control, moving files and running commands. People and agents have separate rules, so you can give an agent less than a person. If the <b>Policy</b> shows red, the Device has not picked up its latest Policy: it is offline, or <b>Policy Updates</b> is off at the computer. An online Device that takes updates picks up a change within seconds.</p>
<p class="perm"><b>Power Users</b> and above can change a Device's <b>Policy</b>, from one of their <b>Allowed Policies</b> to another.</p>
<h3 id="docs-devices-segment">Segment</h3>
<p>The <b>Segment</b> decides who can reach the Device, and the <b>Policy</b> what they can do on it. Members see a Device when its Segment is assigned to them on <a href="#docs/team"><b>Team</b></a>, or when the Device itself is assigned to them; each adds to the other. An agent signs in as a person, so it reaches the same Devices that person does.</p>
<p class="perm">Every role but <b>Limited</b> can change a Device's <b>Segment</b>. However, <b>Power Users</b> and <b>Operators</b> can only move it to Segments they are assigned.</p>
<h3 id="docs-devices-personal">Personal</h3>
<p>A personal Device is yours alone: it is in no Segment, and only you and the people you invite reach it, whatever their role. A Device becomes personal only when you install it as <b>Personal</b>, from its Connect page, and it stays personal. <b>Max Per Member</b> on the <b>Settings</b> tab is how many each member may have; lowering it deletes nothing.</p>
<p>A member who is removed from the team has their personal Devices deleted.</p>
<h3 id="docs-devices-group">Group</h3>
<p>A <b>Group</b> is a label to help you find Devices. It does not change who can reach the Device or what they can do.</p>
<p class="perm">Every role but <b>Limited</b> can change a Device's <b>Group</b>.</p>
<h3 id="docs-devices-instructions">Instructions</h3>
<p>Instructions are rules people and agents must agree to before using the Device. They are written on the <b>Instructions</b> page and, for one Device, on the Device. A person accepts the <b>Instructions for People</b> before the Device opens. An agent is given the <b>Instructions for Agents</b> when it connects, and cannot do anything until it agrees.</p>
<p class="perm">Only <b>Power Users</b> and above can modify Instructions.</p>
<h3 id="docs-devices-notes">Notes</h3>
<p><b>Notes for People</b> are never shown to agents. <b>Notes for Agents</b> are given to agents when they connect, and agents can add to them.</p>
<p class="perm">Every role but <b>Limited</b> can modify <b>Notes for People</b>. Only <b>Power Users</b> and above can modify <b>Notes for Agents</b>.</p>
<h3 id="docs-devices-info">Device Info</h3>
<p>The <b>Details</b> tab starts with <b>General</b>: Name, Policy, Segment and Group. Under it is one section for each connection, named as the connection is, with its <b>Status</b>, when it was <b>Accessed</b> and where it is: an <b>Address</b> for Web, SSH and RDP, and for the daemon what the Device reports about itself, updated each time it connects.</p>
<div class="tw"><table><thead><tr><th>Field</th><th>What It Shows</th></tr></thead><tbody>
  <tr><td>Connections</td><td>What reaches the Device, each with its own dot: online, and since when, on the Device's <b>Details</b>. A Device has no status of its own, since its SSH can answer while its Web does not. A daemon goes <b>Offline</b> as soon as its connection drops, or after three minutes without a word; an HTTP, HTTPS, SSH or RDP connection when its port stops answering the check its Jump Server makes every minute. Nothing is written while nothing changes. The Devices pages read it again every 30 seconds.</td></tr>
  <tr><td>Accessed</td><td>In each connection's section: the last time anyone connected through that connection, including agents and API keys.</td></tr>
  <tr><td>Mode</td><td><b>Session</b> for a temporary session, <b>Installed</b> for a permanent one.</td></tr>
  <tr><td>Account</td><td>The account the software runs as on the computer.</td></tr>
  <tr><td>OS, Hostname</td><td>The computer's operating system and name.</td></tr>
  <tr><td>Local IPs</td><td>The local addresses of the Device.</td></tr>
  <tr><td>Version</td><td>The ViewScale Machine software version.</td></tr>
</tbody></table></div>
<h3 id="docs-devices-jump">Connections and Jump Devices</h3>
<p>A Device is reached through its connections: the ViewScale Machine software on it, called <b>Daemon</b> until renamed, and any number of <b>HTTP</b>, <b>HTTPS</b>, <b>SSH</b> and <b>RDP</b> connections, each reached through an installed Device on its network, its <b>Jump Server</b>. A Device has one daemon at most. The <b>Connections</b> column on <b>Devices</b> shows each, with whether it answers, and the Device is online while any one is. One Policy, Segment and set of members cover all of a Device's connections: where an iLO needs a stricter Policy than the server it manages, make it a Device of its own.</p>
<p>A Jump Device is a router, switch, NAS or other box with no ViewScale software on it: a Device with no daemon. It is a Device like any other, with its own Segment and Policy, and starts in the Segment the Devices page is showing. An <b>HTTP</b> or <b>HTTPS</b> Jump Device's page is its Screen, opened at its address, port and <b>Path</b>; an <b>RDP</b> Jump Device's desktop is its Screen too; an <b>SSH</b> Jump Device's login is its Shell. Web and RDP are held to the Jump Device's <b>Screen Control</b>, SSH to its <b>Commands</b>. A Web page stays open with nobody on it, signed in and shared by whoever opens it next, until <b>Clear session</b> or its Jump Server restarts; then it opens signed out. The address bar in the top bar has Back, Forward and an address to go to: a full address, a host, or a path on the page's own host. It shows where the page opened and does not follow the page. When nobody has used the page for 10 minutes its browser closes, and the next to open it starts at the Jump Device's own address.</p>
<p>An RDP Jump Device asks for a username and password when nobody has its desktop open. Type the username as <code>user</code>, <code>DOMAIN\\user</code> or <code>user@domain</code>. The password is used once and kept nowhere. The desktop stays connected with nobody on it, shared by whoever opens it next, until <b>Clear session</b> or the host ends it; only then does the next to open it sign in again. Sign-in uses NTLM: a host that accepts only Kerberos refuses it. The host's certificate is not checked.</p>
<p>Agents connect to a Jump Device as they connect to any Device, held to its own Policy. A Web page needs no sign-in: the agent opens it and drives it as a desktop. On SSH and RDP, when somebody is already signed in, they share that login or desktop. When nobody is, an agent signs in with <code>sign_in_create</code>: a username, then a password, or for SSH a private key. An agent cannot seal what it sends, so its password passes through the app server on its way, used once and kept nowhere. A person's sign-in is sealed end to end as always. Any SSH host key, RDP certificate or Web certificate is taken: a Jump Device is reached on its own network, by its address.</p>
<p>A Device is offered as a Jump Server only while its Policy's <b>Jump Server</b> setting is <b>Allow</b>.</p>
<p>On the Connect page, each connection is a button at the foot of the rail, named as the connection is; pressing one shows it. The <b>+</b> under them adds one, on a Jump Device or on a Device whose Policy makes it a Jump Server: a name, the Jump Server it goes through, which starts as the one the Device already uses or the Device itself, the address, and the protocol with its port beside it. Double-click a connection, or press and hold it on a phone, to rename, change or delete it. A daemon is renamed there and nothing else; deleting a Jump Device's last connection deletes the Device.</p>
<p class="perm">Only <b>Power Users</b> and above can add a Jump Device, from the link under the join code, or add, change and delete connections.</p>
<h3 id="docs-devices-ending">Ending a Device</h3>
<p>Open the Device's dialog and use one of these buttons:</p>
<div class="tw"><table><thead><tr><th>Button</th><th>What Happens</th></tr></thead><tbody>
  <tr><td>End</td><td>Ends a temporary session at once and deletes its Device. Its activity stays on the <b>Audit</b>.</td></tr>
  <tr><td>Remove</td><td>Ends a permanent session. The ViewScale Machine software uninstalls itself at once, or when it next connects: the program and its service go, and its audit log stays on the computer. The Device is deleted, and its activity stays on the <b>Audit</b>. On a <b>Jump Server</b>, its Jump Devices are deleted with it; a Jump Device's own <b>Remove</b> deletes it alone.</td></tr>
</tbody></table></div>`],
  ['connect-page','Devices','Connect Page','',`
<p>Press <b>Connect</b> on a Device's row to open it. What you can use depends on the Device's <a href="#docs/policy"><b>Policy</b></a>. Everything on this page is encrypted end to end.</p>
<p>Any site can show this page in a frame, such as a ticket in a helpdesk. Inside the frame you sign in once for that site. No other page of the console can be framed.</p>
<h3 id="docs-connect-page-screen">Screen</h3>
<p>The screen plays as soon as the page opens, with <b>Control</b> on wherever the Policy allows it: your mouse and keyboard work on it, and copy and paste work between your computer and the Device. <b>Control</b>, <b>Sound</b> and <b>Pause</b> are icons in the top bar; turn <b>Control</b> off to watch without a click reaching the Device. Where the Policy asks first, press <b>Control</b> to ask.</p>
<p>If there is no picture, a line on the screen says why. See <a href="#docs/troubleshooting">Troubleshooting</a>.</p>
<p>While this tab is hidden, the screen pauses. A hidden tab with <b>Sound</b> off disconnects after 10 minutes.</p>
<h3 id="docs-connect-page-shell">Shell</h3>
<p>Press <b>Shell</b>, beside the name, to show it in place of the screen: PowerShell on Windows, bash or sh on Linux. Press <b>Screen</b> to go back. A Linux Device with no desktop installed has the Shell alone.</p>
<p>There is one shell for the Device, shared by everybody connected to it, agents included: you see what they type, and they see what you type. Joining shows what is already on it. Leaving signs nobody out: the shell keeps running, signed in, until somebody types <code>exit</code>, like a computer left unlocked. On a Jump Device, <b>Clear session</b> ends its session for everybody: on an SSH Jump Device it signs out, on a Web Jump Device it clears the browser's cookies and sign-ins, and on an RDP Jump Device it closes the connection, so the next to open it signs in again. The Policy's <a href="#docs/policy">Commands</a> setting decides whether you can open it, or whether the person at the computer is asked first, once.</p>
<h3 id="docs-connect-page-rail">Panels</h3>
<div class="tw"><table><thead><tr><th>Panel</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Chat</td><td>Talk to whoever is at the computer.</td></tr>
  <tr><td>Files</td><td>Browse the Device's files, and upload or download them. A folder of up to 10 files and folders downloads as one zip, made in the browser. Drag files onto the panel to upload them to the folder showing. Folders cannot be uploaded.</td></tr>
  <tr><td>Tools</td><td>Keys and shortcuts, like Ctrl + Alt + Del and Alt + Tab. <b>Type</b> types the text in its box on the Device; <b>Copy from Device</b> puts the Device's clipboard in that box. Not on the Shell.</td></tr>
  <tr><td>Elevate</td><td>Run the Device as administrator. The Shell and files then run with administrator rights, and you can see UAC prompts and the sign-in screen. Windows only.</td></tr>
  <tr><td>Pop Out</td><td>Put the screen in a window that stays above other apps. In Chrome and Edge it can be controlled there; in Safari it can only be watched. It is not shown in a browser that cannot do it, which is most phones.</td></tr>
  <tr><td>Install</td><td>Keep a temporary session on its computer. Choose the <b>Segment</b> and <b>Policy</b> it goes on, which start on the session's own, or tick <b>Personal</b> to make it your own, in no Segment. On Windows the computer asks for an administrator; nothing else is asked. Declined, nothing moves.</td></tr>
</tbody></table></div>
<p>The top bar holds the rest. Whoever else is connected shows as faces beside the name; press them to see who is on it and what each is using. The <b>i</b> opens <b>Details</b>, what the Device is, and its <b>Metrics</b> tab, with the route, latency, throughput and frame rate. Invite is beside it, and <b>Clear session</b> where there is a session to clear. Hover any of them for its name. On a phone they fold under <b>More</b>, with their names, and <b>Screen</b> and <b>Shell</b> stay in the bar.</p>
<p class="perm">Every role but <b>Limited</b> can install a session that is online. Its <b>Policy</b> can be changed to one of your <b>Allowed Policies</b> when the session's own is one of them too.</p>
<h3 id="docs-connect-page-inviting">Inviting</h3>
<p>Press <b>Invite</b>, at the right of the top bar, to let one more person onto this Device while you are connected. Choose a <b>Member</b> who cannot reach it yet, or make a <b>Guest</b> link for someone with no account, and press <b>Copy</b> to send it yourself. Nothing is emailed. A guest link opens once: the browser that opens it first keeps it, and any other is refused.</p>
<p>An invite lasts as long as you stay connected. A reload is not leaving: if you are back within a minute, nothing changes. If you are not, everyone you invited is disconnected and their invites end, including a guest link nobody has opened. The Device going offline ends nothing.</p>
<p>Open invites are listed at the top of the <b>Invite</b> dialog. Press <b>Remove</b> to end one now. A Device shared with you is in the yellow table on <b>Devices</b>, with who shared it, while they are connected.</p>
<p>A guest is treated as a person by the Device's <b>Policy</b>, shows as "Name (guest)", and can open nothing but this Device's page.</p>
<p class="perm">Any member connected to a Device they reach can invite another member, <b>Limited</b> included. Only <b>Power Users</b> and above can make guest links. Someone on a Device only by an invite cannot invite. <b>Owners</b> and <b>Admins</b> can remove anyone's invite.</p>`],
  ['join-codes','Other Pages','Join Codes','',`
<p>A join code is what a computer enters to join. Every code names a Segment the Devices go into and a Policy they get, and never whose they are. <b>Add</b> on <b>Devices</b> makes a temporary code for the Segment shown, on the Policy you choose. Permanent codes are on the <b>Permanent Codes</b> tab of <b>Devices</b>, each with its <b>Segment</b> and <b>Policy</b>. To make one, choose a Segment and a Policy there and press <b>Add</b>.</p>
<h3 id="docs-join-codes-kinds">Kinds of Code</h3>
<div class="tw"><table><thead><tr><th>Kind</th><th>What It Does</th></tr></thead><tbody>
  <tr><td>Temporary</td><td>Six digits. Starts one temporary session within 15 minutes, in its Segment and on its Policy. Those are where <b>Install</b> starts.</td></tr>
  <tr><td>Permanent</td><td>Nine digits. Installs any number of Devices into its Segment and never expires.</td></tr>
</tbody></table></div>
<p>To stop a permanent code, click <b>Revoke</b> beside it. Devices that already joined with it stay.</p>
<p class="perm">Every role but <b>Limited</b> can make temporary codes. Only <b>Power Users</b> and above can make or revoke permanent codes. A code names one of its maker's <b>Allowed Policies</b>. <b>Owners</b> and <b>Admins</b> see every permanent code. Other members only see permanent codes for Segments they are in.</p>`],
  ['groups','Other Pages','Groups','groups',`
<p>A Group is a label to help you find Devices. It does not change who can reach a Device or what they can do. To put a Device in a Group, open the Device and set its <b>Group</b> on the <b>Details</b> tab.</p>
<p>Deleting a Group removes the label from its Devices.</p>
<p class="perm">Every role but <b>Limited</b> can make, change and delete Groups. Only <b>Power Users</b> and above can write a Group's Instructions.</p>`],
  ['segments','Other Pages','Segments','segments',`
<p>A Segment decides who can reach a Device. Every Device must be in a Segment. Members see every Device in the Segments assigned to them on <a href="#docs/team"><b>Team</b></a>, and any Device assigned to them on its own. A member with no Segments assigned sees no Device in one.</p>
<p>A Segment has no Policy of its own: the join code names the Policy a Device gets, and moving a Device to another Segment keeps its Policy. A Segment cannot be deleted while it still holds a Device; the join codes naming it are deleted with it. The <b>Default Segment</b> made at first start is an ordinary Segment.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can make, change or delete Segments. <b>Owners</b> and <b>Admins</b> reach only the Segments assigned to them too, and can assign themselves any.</p>`],
  ['policy','Other Pages','Policy','policy',`
<p>A Policy decides what can be done on a Device. Every Device has one Policy. It has separate rules for people and for agents, on the <b>People</b> and <b>Agents</b> tabs. A change reaches each online Device at once, and an offline one when it connects.</p>
<h3 id="docs-policy-settings">Settings</h3>
<p>Each setting is <b>Off</b>, <b>Prompt</b> or <b>Allow</b>. <b>Off</b> refuses. <b>Prompt</b> asks the person at the computer. <b>Allow</b> works without asking.</p>
<div class="tw"><table><thead><tr><th>Setting</th><th>What It Covers</th></tr></thead><tbody>
  <tr><td>Connect</td><td>Opening the Device at all, chat included.</td></tr>
  <tr><td>Commands</td><td>The Shell.</td></tr>
  <tr><td>Screen View</td><td>Watching the screen, and hearing the computer's sound.</td></tr>
  <tr><td>Screen Control</td><td>The mouse and keyboard, choosing a screen, and the clipboard. It cannot be higher than <b>Screen View</b>.</td></tr>
  <tr><td>Files</td><td>Browsing, uploading, downloading and deleting files. People only.</td></tr>
  <tr><td>Elevate</td><td>Running the Device as administrator.*</td></tr>
  <tr><td>Jump Server</td><td>Whether Jump Devices can be added through the Device, and whether it carries connections to them. The Device's own, on the <b>Details</b> tab. Off or Allow only.</td></tr>
</tbody></table></div>
<p class="notes">* For <b>Elevate</b>, <b>Prompt</b> means the person at the computer approves a Windows UAC prompt, every time. <b>Allow</b> also lets you type an administrator's name and password instead.</p>
<h3 id="docs-policy-prompt">Prompt</h3>
<p>The person at the computer is asked on the Device's window, and has one minute to answer.</p>
<div class="tw"><table><thead><tr><th>Setting</th><th>Answers</th><th>An Allow Lasts</th></tr></thead><tbody>
  <tr><td>Connect</td><td>Deny, Allow</td><td>Until everyone has left the Device.</td></tr>
  <tr><td>Commands</td><td>Deny, Allow</td><td>Until everyone has left. It is asked when the Shell is opened, not for each line.</td></tr>
  <tr><td>Screen View and Screen Control</td><td>Deny, View, View and Control*</td><td>Until everyone has left.</td></tr>
  <tr><td>Files</td><td>Deny, Allow</td><td>Until everyone has left.</td></tr>
</tbody></table></div>
<p class="notes">* Only the answers the Policy allows are offered. With <b>Screen View</b> on <b>Allow</b>, the screen starts without asking, and turning on <b>Control</b> asks.</p>
<p>People and agents are asked separately: allowing a person never allows an agent. A <b>Deny</b> is never remembered. <b>Stop allowing</b> on the Device's window takes back every Allow.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can make and change Policies.</p>`],
  ['team','Other Pages','Team','members',`
<p>The <b>Team</b> page lists the members and their roles. Press <b>Add</b> to add someone with an email, a first and last name and, where people sign in with a password, a password. Nothing is sent, so tell them the password. <b>Password</b> starts as a random one, which can be typed over. Its <b>Allowed Segments</b>, <b>Allowed Devices</b> and <b>Allowed Policies</b> tabs set them up from the start; open a member later to change any of it. Every role follows the same rule: a member reaches every Device in a Segment ticked on <b>Allowed Segments</b>, and each Device ticked on <b>Allowed Devices</b>. Nothing ticked is nothing reached.</p>
<p><b>Allowed Policies</b> are the Policies a member can put on a Device: on a join code, at Install and on the Device. It decides nothing about reach. Changing a Device's Policy needs both the one it has and the new one ticked, so nobody takes a Device off a Policy they could not have put it on.</p>
<p><b>Automatically Assign New Segments</b> gives the member every Segment made later, and <b>Automatically Assign New Policies</b> every Policy. A new member starts with both and with every Segment and Policy there is, except a <b>Limited</b> member, who starts with nothing.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> change what a member is allowed, their own included.</p>
<p><b>Disable</b> takes away a member's access but keeps them on the team. Once disabled, <b>Delete</b> takes them off the team and deletes their personal Devices and temporary sessions. Codes they made are cancelled.</p>
<p>An Admin's <b>Sign-in</b> tab on a member sets a new password, typed twice, with <b>Set Password</b>, and ends their sessions, agents and API keys; there is no password reset by email. <b>Reset</b> beside <b>2FA</b> there clears their authenticator, so their next sign-in sets it up again.</p>
<p>The <b>Settings</b> tab of <b>Team</b> has a panel for each way people sign in: <b>Password</b>, <b>Single Sign-On</b> and <b>Identity-Aware Proxy</b>. Tick <b>Enabled</b> on any of them; at least one stays on. The way you signed in with is ticked and cannot be turned off from your own session. A panel shows its fields only while Enabled is ticked, and keeps them while it is off. Turning a way off signs out everyone who signed in with it. Agents and API keys are not affected.</p>
<p>With <b>Password</b>, <b>Enforce 2FA</b> is the same for everybody: <b>Off</b>, <b>Authenticator App</b> or <b>Email Code</b>. With an authenticator app, somebody who has none set up sets one up at their next sign-in. <b>Single Sign-On</b> takes the provider's <b>Issuer</b>, <b>Client ID</b> and <b>Client Secret</b>; register the <b>Redirect URI</b> shown with the provider. The provider handles passwords and 2FA, and changing the provider signs out everyone who signed in through it.</p>
<p><b>Identity-Aware Proxy</b> is for a proxy in front of ViewScale that signs people in itself, such as Cloudflare Access or Google IAP. It puts a signed token in a header on every request; the sign-in page sends it, and nobody types anything. <b>Provider</b> fills in the <b>Header</b>, <b>Keys URL</b> and <b>Issuer</b> for Cloudflare Access or Google IAP; for Cloudflare, put your team's name in place of <code>&lt;team&gt;</code>. <b>Audience</b> is the application's audience tag from the proxy, and <b>Email Claim</b> the claim that holds the address, <code>email</code> unless the proxy says otherwise. The keys are fetched when it is saved, so a wrong <b>Keys URL</b> is refused then. The proxy handles 2FA. The person must already be a member: nobody is added by signing in.</p>
<p>The sign-in page tries the proxy first, and signs in at once when it lets the person through. Otherwise it shows every way that is on: the password form, then <b>Sign In with SSO</b> and <b>Sign In with IAP</b> under it. With <b>Single Sign-On</b> alone it goes straight to the provider; with <b>Identity-Aware Proxy</b> alone it shows why the proxy refused under its button.</p>
<p>With no way left to sign in, delete every account on the server with <code>app-server sql</code> (<code>DELETE FROM users</code>) and restart it. The app server then makes the owner from <code>OWNER_EMAIL</code> and <code>OWNER_PASSWORD</code>, turns <b>Password</b> on and the other ways off, and keeps their settings.</p>
<p>When <b>Enforce 2FA</b> is <b>Email Code</b>, the <b>Password</b> panel also shows the server the codes are sent through: <b>SMTP Host</b>, <b>SMTP Port</b>, <b>SMTP User</b>, <b>SMTP Password</b> and <b>From</b>, the address codes come from. Port 465 is TLS from the start; any other port uses STARTTLS when the server offers it. <b>Email Code</b> is not saved without an <b>SMTP Host</b>. The password is never shown again: leave it blank to keep it. <b>Send Test</b> sends a message to your own address with the saved settings, and shows the mail server's error if it fails.</p>
<p><b>Access</b> on a member's <b>Details</b> tab, a start and an end, limits when a <b>Power User</b>, <b>Operator</b> or <b>Limited</b> member can sign in and use ViewScale, in your browser's time zone. Outside them every request is refused and their status reads <b>Scheduled</b> or <b>Expired</b>. Nothing is signed out, so they are let back in when the time comes round.</p>
<h3 id="docs-team-roles">Roles</h3>
<div class="tw"><table class="grid">
  <thead><tr><th></th><th>Owner</th><th>Admin</th><th>Power User</th><th>Operator</th><th>Limited</th></tr></thead>
  <tbody>
    <tr><td>Reach Devices</td><td colspan="5">Assigned Segments and Assigned Devices</td></tr>
    <tr><td>Connect to Devices</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td></tr>
    <tr><td>Rename, remove Devices</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Install a session</td><td>Yes</td><td>Yes</td><td>Into Assigned Segments</td><td>Into Assigned Segments</td><td class="no">No</td></tr>
    <tr><td>Set a Device's Policy</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Temporary join codes and Groups</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Permanent join codes</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Segments, Policies</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Members, Connections, Settings, Audit</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
    <tr><td>Sign-in, Mail, transfer</td><td>Yes</td><td class="no">No</td><td class="no">No</td><td class="no">No</td><td class="no">No</td></tr>
  </tbody>
</table></div>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can add and change members, and reset anyone's 2FA. Only the <b>Owner</b> can change the <b>Settings</b> tab of <b>Team</b>; <b>Admins</b> can read it. There is only one <b>Owner</b>. To transfer the <b>Owner</b> role, open the member on <b>Team</b>, set their <b>Role</b> to <b>Owner</b> and press <b>Save</b>.</p>`],
  ['connections','Other Pages','Connections','sessions',`
<p>The <b>Connections</b> tab of <b>Team</b> lists everyone signed in: people, agents and API keys. <b>Your Session</b> marks the browser you are using.</p>
<p>To sign someone out, open their connection and click <b>Revoke</b>. Anything they already have open closes at once.</p>
<p>Your name is changed by an <b>Admin</b>, on the member's dialog; an Admin changes their own on their <b>Profile</b>. Your own connections are on your <b>Profile</b>. To sign out everywhere at once, click <b>Sign Out Everywhere</b> there.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can see this tab. <b>Admins</b> cannot revoke the <b>Owner</b>'s connections.</p>`],
  ['audit','Other Pages','Audit','audit',`
<p>The <b>Audit</b> page lists every request made: who made it, when, and on which Device. Press <b>Export</b> to download the audit records.</p>
<p>A Device's own requests are also on the <b>Audit</b> tab of its dialog. Requests and signed-out Connections are kept for the number of <b>Retention Days</b> on the <b>Settings</b> tab; 0 keeps them all.</p>
<p class="perm">Only <b>Owners</b> and <b>Admins</b> can see this page. Other roles see a Device's <b>Audit</b> tab, without IP addresses.</p>`],
  ['agents','Other Pages','Agents','agents',`
<p>The <b>Agents</b> page shows how to add ViewScale to an AI app. <b>MCP</b> lists the apps that connect to ViewScale's MCP server. <b>WebMCP</b> is for an agent working in a browser, its own or one with an agent extension: signed in to this console, it reads what each page can do from the page itself, with nothing to add.</p>
<p>An agent is an AI app, like Claude or ChatGPT, that you add on this page. It signs in as you, so it reaches the same Devices you do. What it can do on a Device is set on the <b>Agents</b> tab of the Device's Policy.</p>
<p>Before it can connect to a Device, it must read that Device's <a href="#docs/instructions"><b>Instructions for Agents</b></a>.</p>
<p>An agent's commands and their output pass through ViewScale unencrypted. See <a href="#docs/security">Security model</a>.</p>
<p class="perm">Agents can never change how people sign in or transfer the <b>Owner</b> role.</p>`],
  ['instructions','Reference','Instructions','',`
<p>The <b>Instructions</b> page holds the organization's and every <b>Segment</b>'s, <b>Policy</b>'s and <b>Group</b>'s. Pick one in the menu to write its <b>People</b> and <b>Agents</b> instructions. People are shown theirs to accept when they connect to a Device, and agents are answered theirs by <code>instructions</code> before they connect. A Device's are on the <b>Instructions</b> tab of the Device.</p>
<p>A person must accept the <b>Instructions for People</b> before a Device's Connect page opens. If they decline, it stays closed. Acceptance is saved in the browser, so another browser asks again.</p>
<p>An agent reads every <b>Instructions for Agents</b> that applies to a Device, with its Policy and notes, before it connects. It must read them again after an hour, before connecting to another Device, or when the Instructions change.</p>
<p class="perm"><b>Power Users</b> and above can write Instructions on Groups and Devices. Only <b>Owners</b> and <b>Admins</b> can write the organization's and those on Segments and Policies.</p>`],
  ['security','Reference','Security Model','',`
<p>A Device connects out to ViewScale. Nothing on the Device listens for incoming connections, and Devices never connect to each other.</p>
<div class="tw"><table><thead><tr><th>Traffic</th><th>Can ViewScale Read It?</th></tr></thead><tbody>
  <tr><td>Screen, keys, clipboard, chat, files</td><td class="no">No</td></tr>
  <tr><td>The Shell from the console</td><td class="no">No</td></tr>
  <tr><td>What an agent types and reads</td><td>Yes</td></tr>
  <tr><td>Policies, members, sign-ins, Audit</td><td>Yes</td></tr>
</tbody></table></div>
<div class="callout warn"><b>Warning</b>Hosted AI models, like Claude and ChatGPT, can read commands before they reach ViewScale. For full security, use an AI model you trust or host yourself.</div>`],
  ['platforms','Reference','Platforms','',`
<div class="tw"><table class="grid">
  <thead><tr><th></th><th>Screen</th><th>Input</th><th>Clipboard</th><th>Sign-In Screen</th></tr></thead>
  <tbody>
    <tr><td>Windows</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes*</td></tr>
    <tr><td>Linux, Xorg</td><td>Yes</td><td>Yes</td><td>Yes</td><td>Yes*</td></tr>
    <tr><td>Linux, GNOME Wayland</td><td>Yes</td><td>Yes</td><td>Yes</td><td class="no">No</td></tr>
    <tr><td>Linux, Hyprland and Sway</td><td>Yes</td><td>Yes</td><td class="no">No</td><td class="no">No</td></tr>
  </tbody>
</table></div>
<p class="notes">* Permanent Devices only.</p>
<p>On Wayland, nothing is shown while nobody is signed in or the screen is locked. Keep an unattended Device from locking.</p>
<h3 id="docs-platforms-linux">Joining on Linux</h3>
<p>Run the command from the join page as any account; it has no <code>sudo</code> in front. A temporary session runs as whoever ran it. Run as root, with <code>| sudo sh</code> or after <code>su -</code>, it can be installed from its Connect page; run as anyone else, <b>Install</b> answers "Install requires root." A permanent code asks for root itself: <code>sudo</code> where the account may use it, otherwise root's password for <code>su</code>.</p>
<p>Linux has no <b>Elevate</b>.</p>`],
  ['troubleshooting','Reference','Troubleshooting','',`
<div class="tw"><table><thead><tr><th>Status</th><th>What It Means</th><th>What to Do</th></tr></thead><tbody>
  <tr><td>Offline.</td><td>The Device is not connected.</td><td>Turn the computer on and connect it to the internet.</td></tr>
  <tr><td>Approval unavailable: no user is signed in.</td><td>Nobody is signed in at the computer to approve the connection or show the desktop.</td><td>Sign in at the computer.</td></tr>
  <tr><td>Display is asleep.</td><td>The display is off.</td><td>Wake the display.</td></tr>
  <tr><td>User refused. / User did not respond.</td><td>The person at the computer refused, or did not answer.</td><td>Press <b>Play</b> to ask again.</td></tr>
  <tr><td>Waiting for approval…</td><td>The Policy is set to <b>Prompt</b>, and the person at the computer has not answered yet.</td><td>Wait up to a minute.</td></tr>
  <tr><td>Not allowed by Policy: person_connect is off.</td><td>The Policy's setting is <b>Off</b>.</td><td>Change the setting on the Policy.</td></tr>
  <tr><td>View only</td><td><b>Screen Control</b> is <b>Off</b>, or was not allowed at the computer.</td><td>Turn on <b>Control</b> to ask, or change <b>Screen Control</b> on the Policy.</td></tr>
  <tr><td>Expired or unknown.</td><td>The join code is used up or wrong.</td><td>Make a new code.</td></tr>
  <tr><td>Install requires root.</td><td>The Linux session runs as a normal account.</td><td>End it, and run the join page's command again as root, with <code>| sudo sh</code> or after <code>su -</code>.</td></tr>
</tbody></table></div>`],
  ['api','Reference','API','',`
<p>Everything in the console can also be done through the API. Make a key in your <b>Profile</b>, on the <b>API Keys</b> tab. The key is shown only once, so copy it right away. Send it with every request:</p>
<pre><code>curl -H "Authorization: Bearer &lt;key&gt;" \\
https://&lt;your host&gt;/api/devices</code></pre>
<p>To stop a key, click <b>Revoke</b> next to it. It is listed with your Connections too.</p>
<p class="perm">Every member makes their own keys, from a browser. A key acts as you, with your role. Changing your password ends every key you hold.</p>`],
  ['about','Reference','About','',`
<p>Remote access to computers, for people and for AI agents, under Policies their owners set. What happens on a computer is encrypted between it and whoever is reaching it.</p>
<div class="rows">
  <div class="r"><span class="m">Release</span><span class="row right" id="aboutRelease">-</span></div>
  <div class="r"><span class="m">Device Builds</span><span class="row right" id="aboutBuilds">-</span></div>
  <div class="r"><span class="m">Made By</span><span class="row right"><a class="link" href="https://incodewespeak.com">InCodeWeSpeak®</a></span></div>
</div>
<h3 id="open-source">Open-Source Software</h3>
<p>ViewScale is free software under the GNU Affero General Public License, version 3. Whoever runs a changed copy for others must offer them its source.</p>
<p>The daemon on each Device is built with:</p>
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
