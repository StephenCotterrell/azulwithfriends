export const homeScreenApp = page => page.getByRole('region', {name: 'Player settings', exact: true})
  .locator('details.home-screen-app');

export async function openHomeScreenApp(page) {
  await page.getByRole('button', {name: 'Player menu', exact: true}).click();
  const app = homeScreenApp(page);
  await app.locator('summary').click();
  return app;
}
