export const recentGamesTrigger = page => page.getByRole('button', {name: 'My Games', exact: true});
export const recentGamesDialog = page => page.getByRole('dialog', {name: 'Recent games', exact: true});

export async function openRecentGames(page) {
  await recentGamesTrigger(page).click();
  const dialog = recentGamesDialog(page);
  await dialog.waitFor();
  return dialog;
}

export async function openAllGames(page) {
  const dialog = await openRecentGames(page);
  await dialog.getByRole('link', {name: 'View all games', exact: true}).click();
  await page.waitForURL(url => url.pathname === '/my-games');
  await page.getByRole('heading', {name: 'My Games', exact: true}).waitFor();
}
