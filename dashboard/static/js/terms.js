// The color of a term: eight of them, in turn.
const COUNT = 8;
const slot = (term) => ((term - 1) % COUNT) + 1;

export const termClass = (term) => (term > 0 ? `t${slot(term)}` : "");

let values;
/** The same color for canvas drawing, read from tokens.css. */
export function termColor(term) {
  if (!values) {
    const css = getComputedStyle(document.documentElement);
    values = Array.from({ length: COUNT }, (_, i) => css.getPropertyValue(`--term-${i + 1}`).trim());
  }
  return values[slot(Math.max(1, term)) - 1];
}
