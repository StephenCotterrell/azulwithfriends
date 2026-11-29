import { devices as presets } from 'playwright';

const phoneUA = presets['iPhone 17'].userAgent;
// Full-width Safari on iPad normally identifies as a Mac; keep touch and mobile layout enabled.
const tabletUA = presets['Desktop Safari'].userAgent;
const orientations = ['portrait', 'landscape'];

function dimensions(width, height, orientation) {
  return orientation === 'portrait' ? { width, height } : { width: height, height: width };
}

// Full logical display. Use when checking an exact frame or when a browser-content
// rectangle has not been verified. A Playwright context has no physical system UI.
function fullDisplay(id, width, height, deviceScaleFactor, userAgent, models) {
  return orientations.map(orientation => {
    const viewport = dimensions(width, height, orientation);
    return { id: `${id}-${orientation}`, engine: 'webkit', orientation, models,
      screen: viewport, viewport, deviceScaleFactor, userAgent, isMobile: true, hasTouch: true };
  });
}

// For these classes the locked Playwright catalog supplies separate page viewports.
// In particular, the landscape viewport is often narrower than the physical screen.
function catalogDisplay(id, presetName, models) {
  const portrait = presets[presetName];
  const logical = portrait.screen || portrait.viewport;
  return orientations.map(orientation => {
    const preset = orientation === 'portrait' ? portrait : presets[`${presetName} landscape`];
    return { id: `${id}-${orientation}`, engine: preset.defaultBrowserType, orientation, models,
      screen: dimensions(logical.width, logical.height, orientation), viewport: preset.viewport,
      deviceScaleFactor: preset.deviceScaleFactor, userAgent: preset.userAgent,
      isMobile: preset.isMobile, hasTouch: preset.hasTouch };
  });
}

const desktops = ['chromium', 'firefox', 'webkit'].map(engine => ({
  id: `desktop-${engine}`, engine, orientation: 'landscape',
  screen: { width: 1440, height: 900 }, viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 1, isMobile: false, hasTouch: false, models: ['Desktop browser window'],
}));

export const devices = [
  ...fullDisplay('iphone-320', 320, 568, 2, phoneUA, ['iPhone SE (1st generation)', 'iPhone 5s']),
  ...fullDisplay('iphone-375-se', 375, 667, 2, phoneUA, ['iPhone SE (2nd generation)', 'iPhone SE (3rd generation)', 'iPhone 8']),
  ...catalogDisplay('iphone-375-mini', 'iPhone 13 Mini', ['iPhone 12 mini', 'iPhone 13 mini', 'iPhone X', 'iPhone XS', 'iPhone 11 Pro']),
  ...fullDisplay('iphone-390', 390, 844, 3, phoneUA, ['iPhone 12', 'iPhone 12 Pro', 'iPhone 13', 'iPhone 13 Pro', 'iPhone 14', 'iPhone 16e', 'iPhone 17e']),
  ...catalogDisplay('iphone-393', 'iPhone 15', ['iPhone 14 Pro', 'iPhone 15', 'iPhone 15 Pro', 'iPhone 16']),
  ...catalogDisplay('iphone-402', 'iPhone 17 Pro', ['iPhone 16 Pro', 'iPhone 17', 'iPhone 17 Pro', 'iPhone 18 Pro']),
  ...catalogDisplay('iphone-414-2x', 'iPhone 11', ['iPhone XR', 'iPhone 11']),
  ...catalogDisplay('iphone-414-3x', 'iPhone 11 Pro Max', ['iPhone XS Max', 'iPhone 11 Pro Max']),
  ...catalogDisplay('iphone-420-air', 'iPhone Air', ['iPhone Air']),
  ...catalogDisplay('iphone-428', 'iPhone 14 Plus', ['iPhone 12 Pro Max', 'iPhone 13 Pro Max', 'iPhone 14 Plus']),
  ...catalogDisplay('iphone-430', 'iPhone 16 Plus', ['iPhone 14 Pro Max', 'iPhone 15 Plus', 'iPhone 15 Pro Max', 'iPhone 16 Plus']),
  ...catalogDisplay('iphone-440', 'iPhone 17 Pro Max', ['iPhone 16 Pro Max', 'iPhone 17 Pro Max', 'iPhone 18 Pro Max']),
  ...fullDisplay('iphone-duo-outer', 466, 678, 3, phoneUA, ['iPhone Duo (outer display)']),
  ...fullDisplay('iphone-duo-inner', 669, 951, 3, phoneUA, ['iPhone Duo (inner display)']),
  ...fullDisplay('ipad-mini-8-3', 744, 1133, 2, tabletUA, ['iPad mini (6th generation)', 'iPad mini (A17 Pro)']),
  ...fullDisplay('ipad-mini-8-5', 756, 1158, 2, tabletUA, ['iPad mini (A20 Pro)']),
  ...fullDisplay('ipad-10-2', 810, 1080, 2, tabletUA, ['iPad (7th generation)', 'iPad (8th generation)', 'iPad (9th generation)']),
  ...fullDisplay('ipad-air-11', 820, 1180, 2, tabletUA, ['iPad (10th generation)', 'iPad (A16)', 'iPad Air (4th generation)', 'iPad Air (5th generation)', 'iPad Air 11-inch (M2, M3, M4)']),
  ...fullDisplay('ipad-pro-11-2018-2022', 834, 1194, 2, tabletUA, ['iPad Pro 11-inch (1st generation)', 'iPad Pro 11-inch (2nd generation)', 'iPad Pro 11-inch (3rd generation)', 'iPad Pro 11-inch (4th generation)']),
  ...fullDisplay('ipad-pro-11', 834, 1210, 2, tabletUA, ['iPad Pro 11-inch (M4, M5)']),
  ...fullDisplay('ipad-air-13', 1024, 1366, 2, tabletUA, ['iPad Air 13-inch (M2, M3, M4)', 'iPad Pro 12.9-inch (1st–6th generation)']),
  ...fullDisplay('ipad-pro-13', 1032, 1376, 2, tabletUA, ['iPad Pro 13-inch (M4, M5)']),
  ...catalogDisplay('android-galaxy-s24', 'Galaxy S24', ['Samsung Galaxy S24']),
  ...catalogDisplay('android-pixel-7', 'Pixel 7', ['Google Pixel 7', 'Google Pixel 7a']),
  ...catalogDisplay('android-galaxy-tab', 'Galaxy Tab S4', ['Samsung Galaxy Tab S4']),
  ...desktops,
];

export default devices;
