import {
  Badge,
  createTheme,
  defaultVariantColorsResolver,
  getThemeColor,
  virtualColor,
  type MantineColorsTuple,
} from "@mantine/core";

const lilac: MantineColorsTuple = [
  "#f5f3ff",
  "#ede8ff",
  "#dcd4ff",
  "#c0aeff",
  "#a184ff",
  "#805bf0",
  "#6038ce",
  "#502ab7",
  "#48269e",
  "#402583",
];

const mint: MantineColorsTuple = [
  "#effcf8",
  "#dcf8ef",
  "#baf0df",
  "#8be4ca",
  "#60d8b6",
  "#42cda8",
  "#2ebc98",
  "#24977b",
  "#227862",
  "#1f6252",
];

const sakura: MantineColorsTuple = [
  "#fff0f6",
  "#ffe3ed",
  "#ffc9dd",
  "#f7a8c7",
  "#ff85b2",
  "#ff74a7",
  "#ee5089",
  "#ca266b",
  "#ac1c5d",
  "#531636",
];

const sun: MantineColorsTuple = [
  "#fff9db",
  "#fff3bf",
  "#ffe88a",
  "#ffdc5c",
  "#ffd43b",
  "#fcc419",
  "#fab005",
  "#f59f00",
  "#e08a00",
  "#c77700",
];

export const sliprampTheme = createTheme({
  colors: {
    brand: virtualColor({ name: "brand", light: "lilac", dark: "blue" }),
    lilac,
    mint,
    sakura,
    sun,
  },
  cursorType: "pointer",
  defaultRadius: "md",
  fontFamily: '"Manrope Variable", "Avenir Next", "Segoe UI", sans-serif',
  fontFamilyMonospace:
    '"Geist Mono Variable", "SFMono-Regular", Consolas, "Liberation Mono", monospace',
  headings: {
    fontFamily: '"Manrope Variable", "Avenir Next", "Segoe UI", sans-serif',
    fontWeight: "750",
    sizes: {
      h1: { fontSize: "2rem", fontWeight: "800" },
      h2: { fontSize: "1.375rem" },
      h3: { fontSize: "1.125rem" },
    },
  },
  primaryColor: "brand",
  variantColorResolver: (input) => {
    const colors = defaultVariantColorsResolver(input);
    if (input.variant === "filled" && input.color === input.theme.primaryColor) {
      return { ...colors, color: "var(--mantine-primary-color-contrast)" };
    }
    return colors;
  },
  components: {
    Anchor: { defaultProps: { size: "sm" } },
    Badge: Badge.extend({
      defaultProps: { radius: "xl", tt: "capitalize" },
      styles: (theme, { color = theme.primaryColor }) => ({
        root: {
          "--slipramp-badge-tone": getThemeColor(
            color in theme.colors ? `${color}.3` : color,
            theme,
          ),
        },
      }),
    }),
    Button: { defaultProps: { radius: "md", size: "sm" } },
    Paper: { defaultProps: { radius: "md" } },
  },
});
