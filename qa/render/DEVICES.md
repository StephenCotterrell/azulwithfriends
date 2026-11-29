# Render audit device coverage

The November 29, 2026 matrix has 53 browser profiles. Each phone and tablet runs in both orientations. The three desktop engines use the same 1440×900 window so their results are directly comparable. The model names in `devices.mjs` identify a **logical screen geometry**. One representative browser viewport is used for each orientation of that geometry. Browser toolbars, camera cutouts and software versions can differ between models that have the same screen size. [Apple iPhone comparison](https://www.apple.com/iphone/compare/) · [Apple iPad comparison](https://www.apple.com/ipad/compare/) · [Apple HIG layout guidance](https://developer.apple.com/design/human-interface-guidelines/layout)

## Screen and viewport sizes

All dimensions below are CSS pixels at default page zoom. `screen` describes the logical screen. `viewport` is the actual content rectangle passed to the browser. DPR is the emulated number of rendering pixels per CSS pixel. Azul sets `width=device-width, initial-scale=1`. For a **frame** entry the viewport fills the logical display, which gives a reproducible upper bound on space. For a **browser** entry the viewport comes directly from the named Playwright 1.63.0 preset. Some presets include a smaller content rectangle for browser controls. For example, an Air in landscape gets 794×370 of content on a 912×420 logical screen. [Apple’s Safari viewport guide](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/SafariWebContent/UsingtheViewport/UsingtheViewport.html) · [Microsoft’s versioned device catalog](https://github.com/microsoft/playwright/blob/v1.63.0/packages/isomorphic/deviceDescriptorsSource.json)

Append `-portrait` or `-landscape` to the mobile ID in the first column. The manifest includes the complete list of represented models for each ID. The browser examples identify the model whose content geometry is used.

| ID | Model family or representative preset | Screen, portrait | Viewport, portrait | Viewport, landscape | DPR | Basis |
| --- | --- | --- | --- | --- | --- | --- |
| `iphone-320` | SE (1st gen), 5s | 320×568 | 320×568 | 568×320 | 2 | Frame, legacy regression |
| `iphone-375-se` | SE (2nd/3rd gen), 8 | 375×667 | 375×667 | 667×375 | 2 | Frame, home button |
| `iphone-375-mini` | 13 mini preset, 12 mini, X/XS/11 Pro size | 375×812 | 375×629 | 712×327 | 3 | Browser |
| `iphone-390` | 12/13/14, 16e and 17e size | 390×844 | 390×844 | 844×390 | 3 | Frame |
| `iphone-393` | 15 preset, 14 Pro/15 Pro/16 size | 393×852 | 393×659 | 734×343 | 3 | Browser |
| `iphone-402` | 17 Pro preset, 16 Pro/17/18 Pro size | 402×874 | 402×681 | 756×352 | 3 | Browser |
| `iphone-414-2x` | 11 preset, XR size | 414×896 | 414×715 | 800×364 | 2 | Browser |
| `iphone-414-3x` | 11 Pro Max preset, XS Max size | 414×896 | 414×715 | 808×364 | 3 | Browser |
| `iphone-420-air` | Air preset | 420×912 | 420×719 | 794×370 | 3 | Browser |
| `iphone-428` | 14 Plus preset, 12/13 Pro Max size | 428×926 | 428×746 | 832×378 | 3 | Browser |
| `iphone-430` | 16 Plus preset, 14/15 Pro Max and 15 Plus size | 430×932 | 430×739 | 814×380 | 3 | Browser |
| `iphone-440` | 17 Pro Max preset, 16/18 Pro Max size | 440×956 | 440×763 | 838×390 | 3 | Browser |
| `iphone-duo-outer` | Duo cover display | 466×678 | 466×678 | 678×466 | 3 | Frame |
| `iphone-duo-inner` | Duo unfolded display | 669×951 | 669×951 | 951×669 | 3 | Frame |
| `ipad-mini-8-3` | mini (6th gen, A17 Pro) | 744×1133 | 744×1133 | 1133×744 | 2 | Frame |
| `ipad-mini-8-5` | mini (A20 Pro) | 756×1158 | 756×1158 | 1158×756 | 2 | Frame |
| `ipad-10-2` | iPad (7th–9th gen) | 810×1080 | 810×1080 | 1080×810 | 2 | Frame |
| `ipad-air-11` | 10th gen/A16 iPad, 10.9/11-inch Air | 820×1180 | 820×1180 | 1180×820 | 2 | Frame |
| `ipad-pro-11-2018-2022` | 11-inch Pro (1st–4th gen) | 834×1194 | 834×1194 | 1194×834 | 2 | Frame |
| `ipad-pro-11` | 11-inch Pro (M4/M5) | 834×1210 | 834×1210 | 1210×834 | 2 | Frame |
| `ipad-air-13` | 13-inch Air, 12.9-inch Pro | 1024×1366 | 1024×1366 | 1366×1024 | 2 | Frame |
| `ipad-pro-13` | 13-inch Pro (M4/M5) | 1032×1376 | 1032×1376 | 1376×1032 | 2 | Frame |
| `android-galaxy-s24` | Galaxy S24 preset | 360×780 | 360×780 | 780×360 | 3 | Browser |
| `android-pixel-7` | Pixel 7 preset, 7a size | 412×915 | 412×839 | 863×360 | 2.625 | Browser |
| `android-galaxy-tab` | Galaxy Tab S4 preset | 712×1138 | 712×1138 | 1138×712 | 2.25 | Browser |

`desktop-chromium`, `desktop-firefox` and `desktop-webkit` each use DPR 1, landscape and a non-touch pointer. The handset and tablet profiles request touch input and mobile page layout. Android uses Chromium. Apple profiles use WebKit with the locked preset’s mobile Safari UA family or, for a full-width iPad, the desktop Safari UA family. iPad Safari commonly presents a macOS UA. The UA is a compatibility input to the browser, independent of the model, and its version identifies the emulation profile. [WebKit on desktop-class browsing on iPad](https://webkit.org/blog/9674/new-webkit-features-in-safari-13/) · [Playwright emulation](https://playwright.dev/docs/emulation)

## How the sizes were verified

- Apple documents the SE’s 320×568 point bounds and 2× scale. The larger home-button SE has a 750×1334 panel. The 17e has a 1170×2532 panel, and the two 18 Pro models have 1206×2622 and 1320×2868 panels. The corresponding current Playwright classes give the 3× logical dimensions used above. [Apple’s archived display table](https://developer.apple.com/library/archive/documentation/DeviceInformation/Reference/iOSDeviceCompatibility/Displays/Displays.html) · [SE specs](https://support.apple.com/en-us/111866) · [17e specs](https://www.apple.com/iphone-17e/specs/) · [18 Pro specs](https://www.apple.com/iphone-18-pro/specs/)
- The 414×896-point iPhone XR/11 and XS Max/11 Pro Max groups have different rendering densities. The iPhone 11’s 828×1792 panel renders at 2×, while the 11 Pro Max’s 1242×2688 panel renders at 3×. Their landscape browser presets also differ by eight CSS pixels in width. The 10.2-inch iPad (7th–9th generation) renders a 1620×2160 panel at 2×. The 2018–2022 11-inch iPad Pro renders a 1668×2388 panel at 2×, 16 logical pixels shorter than its M4/M5 successor in portrait. [iPhone 11 and 11 Pro Max comparison](https://www.apple.com/iphone/compare/?modelList=iphone-11-pro-max,iphone-11) · [9th-generation iPad specs](https://support.apple.com/en-us/111898) · [4th-generation 11-inch iPad Pro specs](https://support.apple.com/en-us/111842)
- Native panel resolution and device scale can diverge. The 13 mini has a 1080×2340 panel but the browser preset renders at 375×812 logical and DPR 3. For Duo, Apple gives outer/inner physical panels of 1398×2034 and 1878×2670. A first-hand UIScreen/UIWindow measurement of iOS 27.1 gives 466×678 and 669×951 logical points and 3× rendering on both. The inner panel downsamples. Rotating the outer frame exercises short-height layout. The source measured that display closed in portrait only. [13 mini specs](https://support.apple.com/en-us/111873) · [Duo specs](https://www.apple.com/iphone-duo/specs/) · [Duo on-device measurements](https://note.com/loyal_yuu0716/n/nc30823b712e0?hl=en)
- With iPad’s 2× scale, the A20 Pro mini’s 1512×2316 panel yields 756×1158. The preceding mini is 1488×2266. Current Air panels are 1640×2360 and 2048×2732. Current Pros are 1668×2420 and 2064×2752. The small differences between the 11-inch Air/Pro and 13-inch Air/Pro warrant separate tests. [Earlier mini specs](https://support.apple.com/en-us/111886) · [Current mini specs](https://www.apple.com/ipad-mini/specs/) · [iPad specs](https://www.apple.com/ipad-11/specs/) · [Air specs](https://www.apple.com/ipad-air/specs/) · [Pro specs](https://www.apple.com/ipad-pro/specs/)

## Reading the results

A passing cell covers the documented content rectangle in the recorded engine build. Phone coverage emphasizes iPhone 12 onward, the two SE shapes and both Duo displays. The iPad rows cover the current mini/iPad/Air/Pro families plus representative earlier geometries. Android rows sample a narrow handset, a fractional-DPR handset and a tablet. A 1440×900 desktop window tests an engine independently of a specific monitor or laptop panel. [Apple’s layout guidance](https://developer.apple.com/design/human-interface-guidelines/layout) · [Microsoft’s device catalog](https://github.com/microsoft/playwright/blob/v1.63.0/packages/isomorphic/deviceDescriptorsSource.json)

Use a physical iPhone or iPad for the Safari address/tab bar while scrolling, keyboard occlusion, the home indicator, notch/island and safe-area insets, fold transitions, iPad window resizing, system fonts, Dynamic Type/Larger Text, Display Zoom, VoiceOver and thumb reach. Rotated captures use fresh contexts and exercise a static orientation. Browser-reduced rectangles reproduce available space without reproducing the chrome that takes it up. Linux WebKit is a Playwright browser build. Rendering and accessibility features can differ from the shipping Apple OS. [WebKit on safe areas](https://webkit.org/blog/7929/designing-websites-for-iphone-x/) · [Apple HIG layout](https://developer.apple.com/design/human-interface-guidelines/layout) · [Playwright browser guidance](https://playwright.dev/docs/browsers#webkit)
