/* The groups section of the console. */

// Groups are a label on a Device.
const GROUP=namedSection({view:'groups',noun:'group',prefix:'grp',
  list:()=>GROUPS,get:R,write:'operator',
  column:'Segment',cell:n=>n.segmentName?b(esc(n.segmentName)):'<span class="m">-</span>'});
const createGroup=GROUP.create,saveGroup=GROUP.save,deleteGroup=GROUP.remove;
