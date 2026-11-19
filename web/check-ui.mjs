#!/usr/bin/env node
/* Fails when a page styles itself instead of using the shared system, or
   calls a function nothing defines.
   Run: node web/check-ui.mjs

   What it reads: the pages a person signs in, joins, and works on -- the
   console, web/html/index.html, web/html/connect.html (a Device's Connect page),
   web/html/login.html and web/html/join.html -- each with every script it
   runs: its inline <script> blocks and the files its <script src> tags name.
   Every check below runs on a page and its scripts as one text. The other
   static pages (about, privacy, terms) are not read. */
import {readFileSync} from 'node:fs';

const SHEETS = ['web/css/common.css', 'web/css/connect.css'];
const PAGES  = ['index', 'connect', 'login', 'join']
  .map(name => `web/html/${name}.html`);

const css = SHEETS.map(f => readFileSync(f, 'utf8')).join('\n');
const known = new Set([...css.matchAll(/\.([a-zA-Z][\w-]*)/g)].map(m => m[1]));
const tokens = new Set([...css.matchAll(/--([\w-]+):/g)].map(m => m[1]));

let bad = 0;
const fail = (file, msg) => { console.error(`${file}: ${msg}`); bad++; };

/* The script files a page runs: each local <script src>, as web/js/<name>.
   Inline blocks are part of the page's own text already. */
const filesOf = (html) => [...html.matchAll(/<script\b[^>]*\ssrc="\/web\/js\/([\w.-]+\.js)"/g)]
  .map(m => readFileSync(`web/js/${m[1]}`, 'utf8'));
const inlineOf = (html) => [...html.matchAll(/<script(?![^>]*\ssrc=)[^>]*>([\s\S]*?)<\/script>/g)].map(m => m[1]);

for (const file of PAGES) {
  const page = readFileSync(file, 'utf8');
  const html = [page, ...filesOf(page)].join('\n');

  if (/<style[\s>]/.test(html))
    fail(file, 'has a <style> block — styling belongs in common.css');

  /* Only attributes count. A page documenting the system quotes CSS in its own
     prose, and an earlier version of this check failed on exactly that. */
  const tags = [...html.matchAll(/<[a-zA-Z][^>]*>/g)].map(m => m[0]);

  for (const tag of tags) {
    for (const m of tag.matchAll(/\sstyle="([^"]*)"/g))
      fail(file, `inline style: ${m[1].slice(0, 60)}`);
    /* Only where a colour can actually be set. A URL fragment such as
       href="#access/1" is not the colour #acce. */
    for (const m of tag.matchAll(/\s(?:style|fill|stroke|color)="([^"]*)"/g))
      for (const hex of m[1].matchAll(/#[0-9a-fA-F]{3,8}\b/g))
        fail(file, `hardcoded colour ${hex[0]} — use a token`);
  }

  /* One empty state, one shape. Every screen with nothing on it said the same
     thing through nothingFound() except the few that wrote their own heading --
     "No Metrics yet", "No Scripts yet" -- so the product had three ways of
     saying nothing is here. A heading is allowed to be specific when it is
     answering rather than reporting emptiness ("No such Device", a refusal, a
     failure to read), which is why this looks for the shapes that are reporting
     it: a heading opening with No or Nothing inside a .empty block. */
  for (const m of html.matchAll(/<div class="empty"><b>((?:No|Nothing)[^<]*)<\/b>/g)) {
    const heading = m[1].trim();
    if (heading === 'Empty') continue;
    if (/^No such |^No access/.test(heading)) continue;
    fail(file, `empty state writes its own heading: "${heading}" -- use nothingFound()`);
  }

  const used = new Set();
  for (const m of html.matchAll(/class="([^"$]*)"/g))
    m[1].split(/\s+/).forEach(c => c && !c.startsWith('$') && used.add(c));
  for (const c of used)
    if (!known.has(c)) fail(file, `.${c} has no rule in the shared stylesheets`);
}

for (const m of css.matchAll(/var\(--([\w-]+)\)/g))
  if (!tokens.has(m[1])) fail('common.css', `var(--${m[1]}) is not defined`);

const sizes = [...css.matchAll(/font-size:\s*(\d[\d.]*)px/g)].map(m => m[1]);
if (sizes.length) fail('common.css', `font-size in px, not a token: ${sizes.join(', ')}`);


/*
 * And a function the page calls that nobody defines.
 *
 * A page's scripts are plain scripts sharing one global scope, with no
 * imports, so every function a screen calls is either declared in one of
 * them or provided by the browser. That makes this check cheap and the
 * failure it catches expensive: a rename that misses one call site is a
 * screen that throws the moment somebody opens it, and nothing before this
 * noticed. It shipped exactly once, on Downloads.
 *
 * Whole-word calls only -- `foo(` and not `x.foo(` -- because a method belongs
 * to whatever object it is on, and this cannot know what that is.
 */
const BROWSER = new Set([
  'alert', 'atob', 'btoa', 'clearInterval', 'clearTimeout', 'confirm', 'decodeURIComponent',
  'encodeURIComponent', 'fetch', 'isNaN', 'parseFloat', 'parseInt', 'prompt', 'queueMicrotask',
  'requestAnimationFrame', 'setInterval', 'setTimeout', 'structuredClone',
  'AbortController', 'Array', 'BigInt', 'Blob', 'Boolean', 'Date', 'Error', 'File', 'FormData',
  'Image', 'Intl', 'JSON', 'Map', 'Math', 'Number', 'Object', 'Promise', 'Proxy', 'RegExp',
  'Set', 'String', 'Symbol', 'TextDecoder', 'TextEncoder', 'URL', 'URLSearchParams',
  'Uint8Array', 'WebSocket', 'console', 'crypto', 'document', 'history', 'localStorage',
  'location', 'navigator', 'performance', 'sessionStorage', 'window',
  // Words that read as a call and are not.
  'await', 'case', 'catch', 'delete', 'do', 'else', 'for', 'function', 'if', 'in', 'new', 'of',
  'return', 'super', 'switch', 'throw', 'try', 'typeof', 'void', 'while', 'yield',
]);

for (const file of PAGES) {
  const page = readFileSync(file, 'utf8');
  const scripts = [...filesOf(page), ...inlineOf(page)].join('\n');
  if (!scripts.trim()) continue;

  /* Does it parse at all. Everything below reads the page as text and none of
     it would notice a second `const open_` in the same scope -- which is a
     page that loads, throws, and shows nothing at all. The scripts share one
     scope in the browser, so they are parsed as one here, and a name two
     files both declare fails as it would there. The parser is the only thing
     that catches that, so it runs first. */
  try {
    new Function(scripts);
  } catch (err) {
    fail(file, `does not parse: ${err.message}`);
    continue;
  }

  /* common.js is one of every page's scripts and declares the shared
     behaviour -- hold(), the copy button, the sortable header -- so what it
     defines is defined for the page that loads it. */
  const declared = new Set(BROWSER);
  /* Cut at the first `=` before anything else: `const f=x=>a?b:c` is a
     declaration of f, and splitting on the colon first would declare `c`. What
     is left may still be a destructured alias (`{a: b}`), which is why the
     colon is read after. */
  const declare = (name) => {
    const clean = String(name).split('=')[0].split(':').pop().trim()
      .replace(/[.[(].*$/s, '').replace(/^\.\.\./, '').trim();
    if (/^[A-Za-z_$][\w$]*$/.test(clean)) declared.add(clean);
  };
  for (const m of scripts.matchAll(/\b(?:function|class)\s+([A-Za-z_$][\w$]*)/g)) declare(m[1]);
  for (const m of scripts.matchAll(/\b(?:const|let|var)\s+([^;\n]+)/g))
    for (const part of m[1].split(',')) declare(part);
  for (const m of scripts.matchAll(/[{[]([^{}[\]]*)[}\]]\s*=/g))
    for (const part of m[1].split(',')) declare(part);
  for (const m of scripts.matchAll(/\(([^()]*)\)\s*=>/g))
    for (const part of m[1].split(',')) declare(part);
  for (const m of scripts.matchAll(/function\s*[\w$]*\s*\(([^()]*)\)/g))
    for (const part of m[1].split(',')) declare(part);
  for (const m of scripts.matchAll(/([A-Za-z_$][\w$]*)\s*=>/g)) declare(m[1]);

  /*
   * Only what a template interpolation calls.
   *
   * The screens are built out of template literals, so the prose in them is
   * full of things that read like calls -- "Devices (archived)", "a Policy
   * (yours)" -- and flagging those would make this check something people
   * turn off. Inside `${...}` there is no prose: it is all code, and it is
   * where the failure this exists to catch actually happens, because a screen
   * that names a function that no longer exists throws when it renders.
   */
  /* Every `${...}`, found by counting braces rather than by matching a
     pattern: these nest -- a template inside an interpolation inside a
     template -- and a regex that tries to balance them swallows the inner one,
     which is exactly where the call that shipped broken was hiding. */
  const interpolations = [];
  for (let i = 0; i < scripts.length - 1; i++) {
    if (scripts[i] !== '$' || scripts[i + 1] !== '{') continue;
    let depth = 0;
    for (let j = i + 1; j < scripts.length; j++) {
      if (scripts[j] === '{') depth++;
      else if (scripts[j] === '}' && --depth === 0) {
        interpolations.push(scripts.slice(i + 2, j));
        break;
      }
    }
  }

  const seen = new Set();
  for (const code of interpolations)
    /* Lookbehind rather than a consumed character: in `esc(missing(x))` the
       outer match would eat the `(` that the inner call needs in front of it,
       and the inner one -- the one actually undefined -- would be missed. */
    for (const m of code.matchAll(/(?<![.\w$'"`])([A-Za-z_$][\w$]*)\s*\(/g))
      if (!declared.has(m[1]) && !seen.has(m[1])) {
        seen.add(m[1]);
        fail(file, `${m[1]}() is called by a screen and never defined`);
      }

  /* A handler named by call() runs when it is used, not when the screen is
     drawn, so one nothing defines draws fine and throws on the click. A name
     built at run time ('save'+Noun) is not read. */
  for (const m of scripts.matchAll(/\bcall\(\s*'([A-Za-z_$][\w$]*)'\s*[,)]/g))
    if (!declared.has(m[1]) && !seen.has(m[1])) {
      seen.add(m[1]);
      fail(file, `${m[1]}() is a handler and never defined`);
    }
}

console.log(bad ? `\n${bad} problem${bad > 1 ? 's' : ''}.` : 'UI check passed.');
process.exit(bad ? 1 : 0);
