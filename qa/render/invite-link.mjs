// Read the manual fallback so the invite flow works in browsers that block clipboard writes.
export async function readInviteLink(page) {
  await page.getByRole('button', {name: 'Copy invite link', exact: true}).waitFor();
  await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {configurable: true, value: undefined}));
  await page.getByRole('button', {name: 'Copy invite link', exact: true}).click();
  return page.getByLabel('Invite link', {exact: true}).inputValue();
}
