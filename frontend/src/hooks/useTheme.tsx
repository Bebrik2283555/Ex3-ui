import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ReactNode } from 'react';
import { theme as antdTheme } from 'antd';
import type { ThemeConfig } from 'antd';

export type ThemeMode = 'light' | 'dark' | 'system';

const STORAGE_THEME = 'xui-theme-name';
const STORAGE_MODE = 'theme-mode';
const STORAGE_ACCENT = 'xui-theme-accent';
const STORAGE_CUSTOM_BG = 'xui-theme-custom-bg';
const STORAGE_DARK = 'dark-mode';
const STORAGE_ULTRA = 'isUltraDarkThemeEnabled';
const SCHEME_QUERY = '(prefers-color-scheme: dark)';

export type ThemeName = 'light' | 'dark' | 'ultra' | 'lane' | 'custom';

export const DEFAULT_ACCENT = '#1677ff';
export const DEFAULT_CUSTOM_BG = '#1a1b1f';

function readBool(key: string, fallback: boolean): boolean {
  const raw = localStorage.getItem(key);
  if (raw === null) return fallback;
  return raw === 'true';
}

function systemPrefersDark(): boolean {
  try {
    return window.matchMedia(SCHEME_QUERY).matches;
  } catch {
    return false;
  }
}

function subscribeSystemScheme(onChange: () => void): () => void {
  const mql = window.matchMedia(SCHEME_QUERY);
  mql.addEventListener('change', onChange);
  return () => mql.removeEventListener('change', onChange);
}

function readCustomBg(): string {
  try {
    const raw = localStorage.getItem(STORAGE_CUSTOM_BG);
    return raw && /^#[0-9a-f]{6}$/i.test(raw) ? raw : DEFAULT_CUSTOM_BG;
  } catch {
    return DEFAULT_CUSTOM_BG;
  }
}

function readCustomPreset(): 'lane' | 'custom' | null {
  try {
    const raw = localStorage.getItem(STORAGE_THEME);
    if (raw === 'lane' || raw === 'custom') return raw;
    return null;
  } catch {
    return null;
  }
}

function readMode(): ThemeMode {
  try {
    const raw = localStorage.getItem(STORAGE_MODE);
    if (raw === 'light' || raw === 'dark' || raw === 'system') return raw;
    const rawTheme = localStorage.getItem(STORAGE_THEME);
    if (rawTheme === 'light' || rawTheme === 'lane') return 'light';
    if (rawTheme === 'dark' || rawTheme === 'ultra') return 'dark';
    if (rawTheme === 'custom') {
      return isDarkTheme('custom', readCustomBg()) ? 'dark' : 'light';
    }
    return readBool(STORAGE_DARK, true) ? 'dark' : 'light';
  } catch {
    return 'dark';
  }
}

function readUltra(): boolean {
  try {
    const rawTheme = localStorage.getItem(STORAGE_THEME);
    if (rawTheme === 'ultra') return true;
    return readBool(STORAGE_ULTRA, false);
  } catch {
    return false;
  }
}

function resolveThemeName(
  preset: 'lane' | 'custom' | null,
  mode: ThemeMode,
  ultraRequested: boolean,
  systemDark: boolean,
): ThemeName {
  if (preset) return preset;
  const resolvedDark = mode === 'system' ? systemDark : mode === 'dark';
  if (!resolvedDark) return 'light';
  return ultraRequested ? 'ultra' : 'dark';
}

function nextTheme(mode: ThemeMode, isUltra: boolean): { mode: ThemeMode; ultra: boolean } {
  if (mode === 'light') return { mode: 'dark', ultra: false };
  if (mode === 'dark') {
    return isUltra ? { mode: 'system', ultra: false } : { mode: 'dark', ultra: true };
  }
  return { mode: 'light', ultra: false };
}

function readAccent(): string {
  try {
    const raw = localStorage.getItem(STORAGE_ACCENT);
    return raw && /^#[0-9a-f]{6}$/i.test(raw) ? raw : DEFAULT_ACCENT;
  } catch {
    return DEFAULT_ACCENT;
  }
}

function clampChannel(value: number): number {
  return Math.min(255, Math.max(0, Math.round(value)));
}

function hexToRgb(hex: string): [number, number, number] {
  const value = hex.replace('#', '');
  return [
    parseInt(value.slice(0, 2), 16),
    parseInt(value.slice(2, 4), 16),
    parseInt(value.slice(4, 6), 16),
  ];
}

function rgbToHex(red: number, green: number, blue: number): string {
  return `#${[red, green, blue]
    .map((channel) => clampChannel(channel).toString(16).padStart(2, '0'))
    .join('')}`;
}

function mixColors(from: string, to: string, weight: number): string {
  const [fr, fg, fb] = hexToRgb(from);
  const [tr, tg, tb] = hexToRgb(to);
  return rgbToHex(fr + (tr - fr) * weight, fg + (tg - fg) * weight, fb + (tb - fb) * weight);
}

function lighten(color: string, amount: number): string {
  return mixColors(color, '#ffffff', amount);
}

function darken(color: string, amount: number): string {
  return mixColors(color, '#000000', amount);
}

function linearize(channel: number): number {
  const value = channel / 255;
  return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
}

function relativeLuminance(hex: string): number {
  const [red, green, blue] = hexToRgb(hex);
  return 0.2126 * linearize(red) + 0.7152 * linearize(green) + 0.0722 * linearize(blue);
}

function contrastRatio(foreground: string, background: string): number {
  const lighter = Math.max(relativeLuminance(foreground), relativeLuminance(background));
  const darker = Math.min(relativeLuminance(foreground), relativeLuminance(background));
  return (lighter + 0.05) / (darker + 0.05);
}

export function isLightColor(hex: string): boolean {
  return relativeLuminance(hex) > 0.45;
}

function contrastText(hex: string): string {
  // Cut at white contrast < 4.0 so rich brand blues keep white ink while
  // bright accents (sky, emerald, yellow, white) flip to dark ink >= 4.5:1.
  return contrastRatio('#ffffff', hex) < 4.0 ? '#141414' : '#ffffff';
}

function ensureContrastAgainstSurfaces(
  color: string,
  surfaces: readonly string[],
  blendToward: string,
  minRatio = 4.6,
): string {
  if (surfaces.every((surface) => contrastRatio(color, surface) >= minRatio)) {
    return color;
  }
  let low = 0;
  let high = 1;
  for (let i = 0; i < 18; i += 1) {
    const mid = (low + high) / 2;
    const candidate = mixColors(color, blendToward, mid);
    if (surfaces.every((surface) => contrastRatio(candidate, surface) >= minRatio)) {
      high = mid;
    } else {
      low = mid;
    }
  }
  return mixColors(color, blendToward, high);
}

export function isDarkTheme(name: ThemeName, customBg: string = DEFAULT_CUSTOM_BG): boolean {
  if (name === 'custom') {
    return !isLightColor(customBg);
  }
  return name !== 'light' && name !== 'lane';
}

/** i18n key naming the current mode, used for the toggle's label and tooltip. */
export function themeModeKey(mode: ThemeMode, isUltra: boolean): string {
  if (mode === 'system') return 'menu.themeSystem';
  if (mode === 'light') return 'menu.themeLight';
  return isUltra ? 'menu.themeUltraDark' : 'menu.themeDark';
}

function applyDom(name: ThemeName, customBg: string = DEFAULT_CUSTOM_BG) {
  const isDark = isDarkTheme(name, customBg);
  const isUltra = name === 'ultra';
  document.body.classList.remove('dark', 'light', 'theme-dark', 'theme-light', 'theme-ultra');
  document.body.classList.remove('theme-lane', 'theme-custom');
  document.body.classList.add(isDark ? 'dark' : 'light');
  document.body.classList.add(`theme-${name}`);
  // Native scrollbars read color-scheme, not the body class.
  document.documentElement.style.colorScheme = isDark ? 'dark' : 'light';
  if (isUltra) {
    document.documentElement.setAttribute('data-theme', 'ultra-dark');
  } else if (name === 'lane') {
    document.documentElement.setAttribute('data-theme', 'lane');
  } else if (name === 'custom') {
    document.documentElement.setAttribute('data-theme', 'custom');
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
  const msg = document.getElementById('message');
  if (msg) {
    msg.classList.remove('dark', 'light');
    msg.classList.add(isDark ? 'dark' : 'light');
  }
}

// module load so the document is in the right theme before React mounts.
const initialAccentValue = readAccent();
const initialCustomBg = readCustomBg();
const initialTheme = resolveThemeName(
  readCustomPreset(),
  readMode(),
  readUltra(),
  systemPrefersDark(),
);
applyDom(initialTheme, initialCustomBg);

const DARK_TOKENS = {
  colorBgBase: '#1a1b1f',
  colorBgLayout: '#1a1b1f',
  colorBgContainer: '#23252b',
  colorBgElevated: '#2d2f37',
  colorPrimaryHover: '#2468e5',
  colorPrimaryText: '#73b7ff',
  colorPrimaryTextHover: '#99ceff',
  colorLink: '#73b7ff',
  colorLinkHover: '#99ceff',
  colorLinkActive: '#3c89e8',
  colorInfoText: '#73b7ff',
  colorErrorText: '#ff7875',
};
const ULTRA_DARK_TOKENS = {
  colorBgBase: '#000',
  colorBgLayout: '#000',
  colorBgContainer: '#101013',
  colorBgElevated: '#1a1a1e',
  colorPrimaryHover: '#2468e5',
  colorPrimaryText: '#73b7ff',
  colorPrimaryTextHover: '#99ceff',
  colorLink: '#73b7ff',
  colorLinkHover: '#99ceff',
  colorLinkActive: '#3c89e8',
  colorInfoText: '#73b7ff',
  colorErrorText: '#ff7875',
};
const DARK_LAYOUT_TOKENS = {
  bodyBg: '#1a1b1f',
  headerBg: '#15161a',
  headerColor: '#ffffff',
  footerBg: '#1a1b1f',
  siderBg: '#15161a',
  triggerBg: '#23252b',
  triggerColor: '#ffffff',
};
const ULTRA_DARK_LAYOUT_TOKENS = {
  bodyBg: '#000',
  headerBg: '#050507',
  headerColor: '#ffffff',
  footerBg: '#000',
  siderBg: '#050507',
  triggerBg: '#1a1a1e',
  triggerColor: '#ffffff',
};
const DARK_MENU_TOKENS = {
  darkItemBg: '#15161a',
  darkSubMenuItemBg: '#1a1b1f',
  darkPopupBg: '#23252b',
};
const ULTRA_DARK_MENU_TOKENS = {
  darkItemBg: '#050507',
  darkSubMenuItemBg: '#000',
  darkPopupBg: '#101013',
};
const DARK_CARD_TOKENS = {
  colorBorderSecondary: 'rgba(255, 255, 255, 0.06)',
};
const ULTRA_DARK_CARD_TOKENS = {
  colorBorderSecondary: 'rgba(255, 255, 255, 0.04)',
};

// Lane: warm paper, near-black type and one dark accent. The reference is the
// studio site sklane.com — lots of air, soft cards and no glass effects.
const LANE_TOKENS = {
  colorPrimary: '#141414',
  colorPrimaryText: '#141414',
  colorPrimaryTextHover: '#000000',
  colorPrimaryBg: '#e7e2d7',
  colorPrimaryBgHover: '#dcd5c7',
  colorPrimaryBorder: 'rgba(20, 20, 20, 0.24)',
  colorPrimaryBorderHover: 'rgba(20, 20, 20, 0.42)',
  colorInfo: '#141414',
  colorInfoBg: '#e7e2d7',
  colorInfoBorder: 'rgba(20, 20, 20, 0.24)',
  colorInfoText: '#141414',
  colorLink: '#141414',
  colorLinkHover: '#383838',
  colorLinkActive: '#000000',
  colorText: '#141414',
  colorTextSecondary: 'rgba(20, 20, 20, 0.68)',
  colorTextTertiary: 'rgba(20, 20, 20, 0.58)',
  colorTextLightSolid: '#fbf8f1',
  colorError: '#cf1322',
  colorErrorText: '#cf1322',
  colorSuccessText: '#237804',
  colorWarningText: '#ad6800',
  controlItemBgActive: '#e7e2d7',
  controlItemBgActiveHover: '#dcd5c7',
  controlOutline: 'rgba(20, 20, 20, 0.14)',
  colorBgBase: '#f3efe6',
  colorBgLayout: '#f3efe6',
  colorBgContainer: '#fbf8f1',
  colorBgElevated: '#fffdf8',
  colorBorder: 'rgba(20, 20, 20, 0.16)',
  colorBorderSecondary: 'rgba(20, 20, 20, 0.09)',
  borderRadius: 14,
  borderRadiusLG: 20,
  fontFamily:
    "'Inter', 'Segoe UI', -apple-system, BlinkMacSystemFont, 'Helvetica Neue', Arial, sans-serif",
};
const LANE_LAYOUT_TOKENS = {
  bodyBg: '#f3efe6',
  headerBg: '#f3efe6',
  headerColor: '#141414',
  footerBg: '#f3efe6',
  siderBg: '#efeade',
  triggerBg: '#141414',
  triggerColor: '#fbf8f1',
};
const LANE_MENU_TOKENS = {
  itemBg: 'transparent',
  itemColor: 'rgba(20, 20, 20, 0.78)',
  itemSelectedBg: '#141414',
  itemSelectedColor: '#fbf8f1',
  itemHoverBg: 'rgba(20, 20, 20, 0.06)',
  subMenuItemBg: 'transparent',
};
const LANE_CARD_TOKENS = {
  colorBorderSecondary: 'rgba(20, 20, 20, 0.08)',
};

const STATISTIC_TOKENS = {
  contentFontSize: 17,
  titleFontSize: 11,
};
const LIGHT_CONTRAST_TOKENS = {
  colorPrimaryText: '#0850c5',
  colorPrimaryTextHover: '#003eb3',
  colorLink: '#0850c5',
  colorLinkHover: '#003eb3',
  colorLinkActive: '#002c8c',
  colorInfoText: '#0850c5',
  colorTextDescription: 'rgba(0, 0, 0, 0.58)',
  colorTextTertiary: 'rgba(0, 0, 0, 0.58)',
  colorTextPlaceholder: '#767676',
  colorError: '#cf1322',
  colorErrorText: '#cf1322',
  colorSuccessText: '#237804',
  colorWarningText: '#ad6800',
};
const LIGHT_BUTTON_TOKENS = {
  colorPrimary: '#0958d9',
  colorPrimaryHover: '#2468e5',
  colorPrimaryActive: '#073ea8',
};
const BUTTON_FLAT_SHADOW = {
  primaryShadow: 'none',
  dangerShadow: 'none',
  defaultShadow: 'none',
};

function accentNavigationTokens(itemColor: string, itemHoverColor: string) {
  return {
    Tabs: {
      itemSelectedColor: itemColor,
      itemHoverColor,
      itemActiveColor: itemHoverColor,
      inkBarColor: itemColor,
    },
    Pagination: {
      itemActiveColor: itemColor,
      itemActiveColorHover: itemHoverColor,
    },
  };
}

// The custom theme derives every surface from one background colour, then uses
// the second colour only for interactive accents. Text automatically flips to
// the readable side of the background, so light and dark bases both work.
function buildCustomPalette(background: string, accent: string) {
  const baseLuminance = relativeLuminance(background);
  const light = baseLuminance > 0.45;
  const text = contrastText(background);
  const textSecondary = light ? 'rgba(20, 20, 20, 0.68)' : 'rgba(255, 255, 255, 0.68)';
  const textTertiary = light ? 'rgba(20, 20, 20, 0.58)' : 'rgba(255, 255, 255, 0.58)';
  const textPlaceholder = light ? '#767676' : 'rgba(255, 255, 255, 0.50)';
  const border = light ? 'rgba(20, 20, 20, 0.16)' : 'rgba(255, 255, 255, 0.14)';
  const borderSecondary = light ? 'rgba(20, 20, 20, 0.09)' : 'rgba(255, 255, 255, 0.06)';
  const layout = light ? darken(background, 0.025) : background;
  // Mid-tone bases need a larger lift so cards stay distinguishable from the page.
  const surfaceBoost = baseLuminance < 0.03 ? 0.06 : 0.09;
  const container = light
    ? baseLuminance > 0.9
      ? background
      : lighten(background, 0.35)
    : lighten(background, surfaceBoost);
  const elevated = light ? lighten(background, 0.7) : lighten(background, surfaceBoost + 0.06);
  const frameShade = surfaceBoost > 0.06 ? 0.07 : 0.04;
  const header = light ? background : darken(background, frameShade);
  const sider = light ? darken(background, 0.035) : darken(background, frameShade);
  const triggerBg = light ? darken(background, 0.75) : lighten(background, 0.12);
  const triggerColor = light ? container : text;

  const solidText = contrastText(accent);
  const tintSurface = light ? elevated : container;
  const tintInk =
    contrastRatio(accent, container) >= 1.8 && contrastRatio(accent, elevated) >= 1.8
      ? accent
      : text;
  const rawPrimaryBg = mixColors(tintSurface, tintInk, light ? 0.1 : 0.16);
  const rawPrimaryBgHover = mixColors(tintSurface, tintInk, light ? 0.16 : 0.24);
  const oppositeInk = light ? '#ffffff' : '#000000';
  const fallbackBg = mixColors(tintSurface, text, 0.1);
  const fallbackBgHover = mixColors(tintSurface, text, 0.16);
  const primaryBg =
    contrastRatio(text, rawPrimaryBg) >= 4.5 && contrastRatio(tintSurface, rawPrimaryBg) >= 1.12
      ? rawPrimaryBg
      : contrastRatio(text, fallbackBg) >= 4.5
        ? fallbackBg
        : mixColors(tintSurface, oppositeInk, 0.12);
  const primaryBgHover =
    contrastRatio(text, rawPrimaryBgHover) >= 4.5 &&
    contrastRatio(tintSurface, rawPrimaryBgHover) >= 1.15
      ? rawPrimaryBgHover
      : contrastRatio(text, fallbackBgHover) >= 4.5
        ? fallbackBgHover
        : mixColors(tintSurface, oppositeInk, 0.18);

  const inkTarget = light ? '#000000' : '#ffffff';
  const textSurfaces = [container, elevated, sider, primaryBg, primaryBgHover];
  const primaryText = ensureContrastAgainstSurfaces(accent, textSurfaces, inkTarget, 4.6);
  const primaryTextHover = ensureContrastAgainstSurfaces(
    mixColors(primaryText, inkTarget, 0.22),
    textSurfaces,
    inkTarget,
    5.2,
  );
  const primaryHover = ensureContrastAgainstSurfaces(
    lighten(accent, 0.08),
    [solidText],
    solidText === '#ffffff' ? '#000000' : '#ffffff',
    contrastRatio(solidText, accent) >= 4.5 ? 4.5 : 4.0,
  );
  const statusContrastTokens = light
    ? {
        colorError: '#cf1322',
        colorErrorText: '#cf1322',
        colorSuccessText: '#237804',
        colorWarningText: '#ad6800',
      }
    : {
        colorErrorText: '#ff7875',
      };

  return {
    light,
    primaryText,
    primaryTextHover,
    tokens: {
      colorPrimary: accent,
      colorPrimaryHover: primaryHover,
      colorPrimaryText: primaryText,
      colorPrimaryTextHover: primaryTextHover,
      colorPrimaryBg: primaryBg,
      colorPrimaryBgHover: primaryBgHover,
      controlItemBgActive: primaryBg,
      controlItemBgActiveHover: primaryBgHover,
      controlOutline: light ? 'rgba(20, 20, 20, 0.14)' : 'rgba(255, 255, 255, 0.18)',
      colorInfo: accent,
      colorInfoBg: primaryBg,
      colorInfoText: primaryText,
      colorLink: primaryText,
      colorLinkHover: primaryTextHover,
      colorLinkActive: primaryTextHover,
      colorText: text,
      colorTextSecondary: textSecondary,
      colorTextTertiary: textTertiary,
      colorTextPlaceholder: textPlaceholder,
      colorTextLightSolid: solidText,
      ...statusContrastTokens,
      colorBgBase: background,
      colorBgLayout: layout,
      colorBgContainer: container,
      colorBgElevated: elevated,
      colorBorder: border,
      colorBorderSecondary: borderSecondary,
    },
    layout: {
      bodyBg: layout,
      headerBg: header,
      headerColor: text,
      footerBg: layout,
      siderBg: sider,
      triggerBg,
      triggerColor,
    },
    menu: light
      ? {
          itemBg: 'transparent',
          itemColor: textSecondary,
          itemSelectedBg: accent,
          itemSelectedColor: solidText,
          itemHoverBg: 'rgba(20, 20, 20, 0.06)',
          subMenuItemBg: 'transparent',
        }
      : {
          darkItemBg: header,
          darkSubMenuItemBg: layout,
          darkPopupBg: container,
          darkItemColor: textSecondary,
          darkItemHoverColor: text,
          darkItemHoverBg: 'rgba(255, 255, 255, 0.08)',
          darkItemSelectedBg: accent,
          darkItemSelectedColor: solidText,
        },
    card: { colorBorderSecondary: borderSecondary },
  };
}

// hashed:false drops the `:where(.css-<hash>)` wrapper antd puts around every
// rule. It costs nothing in specificity — `:where()` contributes zero, so the
// panel's own `.ant-*` overrides still win — and it removes roughly 5,700
// wrappers, 16% of the generated stylesheet, from what the browser has to parse.
//
// cssVar.key pins the CSS-variable scope. Every panel page mounts its own
// ConfigProvider (there is no root one), and without a fixed key each mints a
// fresh useId-derived scope, so navigating re-serialises and re-injects the whole
// token block under a new class instead of reusing the one already in the head.
const SHARED_STYLE_CONFIG = {
  hashed: false,
  cssVar: { key: 'xui' },
} as const;

export function buildAntdThemeConfig(
  name: ThemeName = initialTheme,
  accent: string = initialAccentValue,
  customBg: string = initialCustomBg,
): ThemeConfig {
  if (name === 'lane') {
    return {
      ...SHARED_STYLE_CONFIG,
      algorithm: antdTheme.defaultAlgorithm,
      token: LANE_TOKENS,
      components: {
        Layout: LANE_LAYOUT_TOKENS,
        Menu: LANE_MENU_TOKENS,
        Card: LANE_CARD_TOKENS,
        Button: BUTTON_FLAT_SHADOW,
        Statistic: STATISTIC_TOKENS,
        ...accentNavigationTokens('#141414', '#000000'),
      },
    };
  }
  if (name === 'light') {
    return {
      ...SHARED_STYLE_CONFIG,
      algorithm: antdTheme.defaultAlgorithm,
      token: LIGHT_CONTRAST_TOKENS,
      components: {
        Statistic: STATISTIC_TOKENS,
        Button: { ...BUTTON_FLAT_SHADOW, ...LIGHT_BUTTON_TOKENS },
        ...accentNavigationTokens('#0850c5', '#003eb3'),
      },
    };
  }
  if (name === 'custom') {
    const palette = buildCustomPalette(customBg, accent);
    return {
      ...SHARED_STYLE_CONFIG,
      algorithm: palette.light ? antdTheme.defaultAlgorithm : antdTheme.darkAlgorithm,
      token: palette.tokens,
      components: {
        Layout: palette.layout,
        Menu: palette.menu,
        Card: palette.card,
        Button: BUTTON_FLAT_SHADOW,
        Statistic: STATISTIC_TOKENS,
        ...accentNavigationTokens(palette.primaryText, palette.primaryTextHover),
      },
    };
  }
  const isUltra = name === 'ultra';
  return {
    ...SHARED_STYLE_CONFIG,
    algorithm: antdTheme.darkAlgorithm,
    token: isUltra ? ULTRA_DARK_TOKENS : DARK_TOKENS,
    components: {
      Layout: isUltra ? ULTRA_DARK_LAYOUT_TOKENS : DARK_LAYOUT_TOKENS,
      Menu: isUltra ? ULTRA_DARK_MENU_TOKENS : DARK_MENU_TOKENS,
      Card: isUltra ? ULTRA_DARK_CARD_TOKENS : DARK_CARD_TOKENS,
      Button: BUTTON_FLAT_SHADOW,
      Statistic: STATISTIC_TOKENS,
      ...accentNavigationTokens('#73b7ff', '#99ceff'),
    },
  };
}

export function pauseAnimationsUntilLeave(elementId: string): void {
  document.documentElement.setAttribute('data-theme-animations', 'off');
  const el = document.getElementById(elementId);
  if (!el) return;
  const restore = () => {
    document.documentElement.removeAttribute('data-theme-animations');
    el.removeEventListener('mouseleave', restore);
    el.removeEventListener('touchend', restore);
    // A keyboard activation fires click without mouseleave/touchend: without
    // these the attribute would stay set and disable every transition.
    el.removeEventListener('blur', restore);
    el.removeEventListener('keyup', restore);
  };
  el.addEventListener('mouseleave', restore);
  el.addEventListener('touchend', restore);
  el.addEventListener('blur', restore);
  el.addEventListener('keyup', restore);
}

interface ThemeContextValue {
  themeName: ThemeName;
  setThemeName: (name: ThemeName) => void;
  accent: string;
  setAccent: (color: string) => void;
  customBg: string;
  setCustomBg: (color: string) => void;
  mode: ThemeMode;
  isDark: boolean;
  /** Ultra dark is a variant of dark and never applies to light. */
  isUltra: boolean;
  toggleTheme: () => void;
  toggleUltra: () => void;
  cycleTheme: () => void;
  antdThemeConfig: ThemeConfig;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  // Read at mount so a preference written by another tab or a test is honoured.
  const [customPreset, setCustomPreset] = useState<'lane' | 'custom' | null>(readCustomPreset);
  const [mode, setModeState] = useState<ThemeMode>(readMode);
  const [ultraRequested, setUltraRequested] = useState<boolean>(readUltra);
  const [accent, setAccentState] = useState<string>(readAccent);
  const [customBg, setCustomBgState] = useState<string>(readCustomBg);
  const systemDark = useSyncExternalStore(subscribeSystemScheme, systemPrefersDark, () => false);

  const themeName = resolveThemeName(customPreset, mode, ultraRequested, systemDark);
  const isDark = isDarkTheme(themeName, customBg);
  const isUltra = themeName === 'ultra';

  useLayoutEffect(() => {
    applyDom(themeName, customBg);
    localStorage.setItem(STORAGE_THEME, themeName);
    localStorage.setItem(STORAGE_MODE, mode);
    // Keep the legacy flags in sync: the subscription page and older builds
    // still read them.
    localStorage.setItem(STORAGE_DARK, String(isDark));
    localStorage.setItem(STORAGE_ULTRA, String(isUltra));
    localStorage.setItem(STORAGE_ACCENT, accent);
    localStorage.setItem(STORAGE_CUSTOM_BG, customBg);
  }, [themeName, mode, customBg, isDark, isUltra, accent]);

  const setThemeName = useCallback(
    (name: ThemeName) => {
      if (name === 'lane' || name === 'custom') {
        setCustomPreset(name);
        setModeState(isDarkTheme(name, customBg) ? 'dark' : 'light');
        setUltraRequested(false);
        return;
      }
      setCustomPreset(null);
      if (name === 'light') {
        setModeState('light');
        setUltraRequested(false);
      } else if (name === 'ultra') {
        setModeState('dark');
        setUltraRequested(true);
      } else {
        setModeState('dark');
        setUltraRequested(false);
      }
    },
    [customBg],
  );
  const setAccent = useCallback((color: string) => {
    if (/^#[0-9a-f]{6}$/i.test(color)) setAccentState(color);
  }, []);
  const setCustomBg = useCallback((color: string) => {
    if (/^#[0-9a-f]{6}$/i.test(color)) setCustomBgState(color);
  }, []);
  const toggleTheme = useCallback(() => {
    setCustomPreset(null);
    setUltraRequested(false);
    setModeState(isDark ? 'light' : 'dark');
  }, [isDark]);
  const toggleUltra = useCallback(() => {
    setCustomPreset(null);
    setModeState('dark');
    setUltraRequested((prev) => !prev);
  }, []);
  const cycleTheme = useCallback(() => {
    setCustomPreset(null);
    const next = nextTheme(mode, isUltra);
    setModeState(next.mode);
    setUltraRequested(next.ultra);
  }, [mode, isUltra]);

  const antdThemeConfig = useMemo(
    () => buildAntdThemeConfig(themeName, accent, customBg),
    [themeName, accent, customBg],
  );

  const value = useMemo<ThemeContextValue>(
    () => ({
      themeName,
      setThemeName,
      accent,
      setAccent,
      customBg,
      setCustomBg,
      mode,
      isDark,
      isUltra,
      toggleTheme,
      toggleUltra,
      cycleTheme,
      antdThemeConfig,
    }),
    [
      themeName,
      setThemeName,
      accent,
      setAccent,
      customBg,
      setCustomBg,
      mode,
      isDark,
      isUltra,
      toggleTheme,
      toggleUltra,
      cycleTheme,
      antdThemeConfig,
    ],
  );

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) throw new Error('useTheme must be used inside <ThemeProvider>');
  return ctx;
}
