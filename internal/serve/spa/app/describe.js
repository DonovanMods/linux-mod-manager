// describe.js - the one description every action button carries (issue
// 686).
//
//   <button class="button" ...${describe("Installs the mods this profile
//     lists and is missing (lmm profile apply).")}>Apply to game…</button>
//
// describe(text) returns the two attributes that make a button explain
// itself:
//
//   - aria-describedby, naming an element that holds the text, so a screen
//     reader announces it after the button's name;
//   - data-tooltip, so tooltip.js shows the same words on hover AND on
//     keyboard focus, keeps them inside the viewport at any width, and lets
//     Escape dismiss them (WCAG 1.4.13). The tooltip element itself stays
//     aria-hidden, so the words are announced once, through the
//     description, never twice.
//
// The described-by elements live in one hidden container at the end of
// <body>, one per distinct text - keyed by the text, so a hundred rows'
// "Skip" share one - rather than beside each button: a sibling would be a
// stray child of a role="menu" or a card's flex row, and a child of the
// button would join its accessible NAME. Hidden content still counts when
// aria-describedby names it directly (accname 1.2, step 2A). An element is
// made the first time its text is described, during the render that draws
// the button, so it exists before the button reaches the page; none is
// ever removed (a button the render loop redraws names the same one).
//
// It is the only way a button explains itself: button_description_test.go
// fails on a button in the covered components that spreads neither it nor
// refusal() below, and on a title attribute on any button.

let host = null;
const ids = new Map();
// next is the number the next id takes. It only ever grows - even when a
// replaced host starts its texts afresh - so an id once given to one text
// never names another, and a button still pointing at an old one names
// nothing rather than the wrong words.
let next = 1;

/** descriptionHost is the hidden container the described-by elements live
 * in, made on first use. */
function descriptionHost() {
  if (!host || !host.isConnected) {
    host = document.createElement("div");
    host.hidden = true;
    host.dataset.descriptions = "";
    document.body.append(host);
    // A host replaced (a test that cleared <body>) starts empty.
    ids.clear();
  }
  return host;
}

/** descriptionID is the id of the element holding text, made on first
 * use. */
function descriptionID(text) {
  const parent = descriptionHost();
  let id = ids.get(text);
  if (!id) {
    id = `description-${next++}`;
    const el = document.createElement("span");
    el.id = id;
    el.textContent = text;
    parent.append(el);
    ids.set(text, id);
  }
  return id;
}

/**
 * describe is the attributes that describe a button: spread them into the
 * tag. `text` is one sentence saying what the button does - and the CLI
 * command it runs, in parentheses, where there is one. `also` is any other
 * id the button is described by (a reason it is off), announced first.
 * An empty text describes nothing.
 */
export function describe(text, also) {
  if (!text) return also ? { "aria-describedby": also } : {};
  const id = descriptionID(text);
  return {
    "aria-describedby": also ? `${also} ${id}` : id,
    "data-tooltip": text,
  };
}

/**
 * refusal is describe() for a button that may be refused (issue 686): with
 * a reason, the button is aria-disabled rather than disabled - so it stays
 * focusable and a keyboard or screen-reader user reaches the reason, which
 * describes it - and its caller drops its onClick; without one, it is
 * described by what it does. Plain `disabled` stays right where the
 * description says only what the button does (a job running, nothing
 * selected yet), since then there is no reason to reach.
 */
export function refusal(reason, description) {
  return reason
    ? { "aria-disabled": "true", ...describe(reason) }
    : describe(description);
}
