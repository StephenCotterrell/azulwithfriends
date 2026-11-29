const key = "azul.last-game.v1";
const experimentalKey = "azul.experimental.last-game.v1";
const slugPattern = /^[a-z]{1,16}(?:-[a-z]{1,16}){3}$/;

export function rememberGame(slug: string, experimental = false) {
  try {
    localStorage.setItem(experimental ? experimentalKey : key, slug);
  } catch {
    // The lobby can still find an unfinished game through the guest session.
  }
}

export function recentGame(experimental = false): string | null {
  try {
    const slug = localStorage.getItem(experimental ? experimentalKey : key);
    return slug && slugPattern.test(slug) ? slug : null;
  } catch {
    return null;
  }
}
