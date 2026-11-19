/* The segments section of the console. */

// Segments answer who reaches a Device.
const SEGMENT=namedSection({view:'segments',noun:'segment',prefix:'seg',
  list:()=>SEGMENTS,get:G,write:'admin',
  column:'Policy',cell:n=>b(esc(n.policyName))});
const createSegment=SEGMENT.create,saveSegment=SEGMENT.save,deleteSegment=SEGMENT.remove;
