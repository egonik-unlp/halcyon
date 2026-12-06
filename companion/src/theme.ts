/**
 * The sign-in and invite pages' layout. Colours, type, buttons and fields come from halcyon's own
 * ui/base.css, which `npm run assets` copies to public/ and the Worker serves without a session (it holds
 * no data), so the companion wears the same tokens as the local UI and follows its light/dark rules. Only
 * what is particular to a narrow sign-in card lives here.
 */
export const PAGE_CSS = `html, body { margin: 0; }
body { background: var(--ground); color: var(--ink); font: 15px/1.55 var(--sans); -webkit-font-smoothing: antialiased;
  display: grid; place-items: center; min-height: 100vh; padding: 1rem; box-sizing: border-box; }
main { max-width: 24rem; width: 100%; background: var(--sheet); border: 1px solid var(--rule);
  border-radius: var(--r); padding: 1.5rem; box-shadow: var(--lift); box-sizing: border-box; }
.brand { display: flex; align-items: center; gap: .5rem; margin: 0 0 1rem; font: 600 1.25rem/1.2 var(--serif); }
.brand img { width: 28px; height: 28px; }
h1 { font: 600 1.25rem/1.2 var(--serif); margin: 0 0 1rem; }
label { display: block; margin-bottom: .25rem; font-weight: 600; font-size: .875rem; }
.input { display: block; width: 100%; min-height: 44px; margin-bottom: .75rem; box-sizing: border-box; }
/* A field's edge at 3:1 against the card (WCAG 1.4.11): base.css's --rule is a hairline for dense pages. */
.input:not([aria-invalid="true"]):not(:focus) { border-color: color-mix(in srgb, var(--ink-3) 70%, var(--sheet)); }
.btn { min-height: 44px; }
.hint { font-size: .875rem; color: var(--ink-2); }
#s:not(:empty) { padding: .5rem .75rem; border-radius: var(--r-sm); background: var(--sunk); color: var(--ink); }
#e:not(:empty) { padding: .5rem .75rem; border-radius: var(--r-sm); background: var(--red-soft); color: var(--ink);
  border-left: 3px solid var(--red); }
`;
