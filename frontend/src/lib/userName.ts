// A user name as headscale 0.30 takes it (types.ValidateUsername): at least
// two characters; the first a letter or a digit 0-9; then letters, digits,
// hyphens, dots and underscores, with at most one "@". Letters and digits of
// any script count.

/** What is wrong with a user name, or null when headscale would take it. */
export function userNameError(name: string): string | null {
  const chars = [...name];
  if (chars.length < 2) return "A name has at least 2 characters.";
  if (!/^[\p{L}0-9]$/u.test(chars[0])) return "A name starts with a letter or a digit.";
  const bad = chars.find((c) => !/^[\p{L}\p{Nd}\-._@]$/u.test(c));
  if (bad !== undefined) {
    return `A name has only letters, digits, hyphens, dots and underscores, and at most one @ — not ${bad === " " ? "a space" : `“${bad}”`}.`;
  }
  if (chars.filter((c) => c === "@").length > 1) return "A name has at most one @.";
  return null;
}
