import {memo} from 'react';
import katex from 'katex';
import 'katex/dist/katex.min.css';

export default memo(function MessageMath({source}: {source: string}) {
 const displayMode = source.startsWith('$$') || source.startsWith('\\[');
 const width = displayMode || source.startsWith('\\(') ? 2 : 1;
 const tex = source.slice(width, -width);
 return <span className={displayMode ? 'message-math display' : 'message-math'} ref={element => {
  if (!element) return;
  try {
   katex.render(tex, element, {
    displayMode, throwOnError: true, strict: 'ignore', maxSize: 10, maxExpand: 500,
    // Reject every command requiring trust, including links, images and HTML.
    trust: () => { throw new Error(); },
   });
  } catch { element.textContent = source; }
 }}/>;
});
