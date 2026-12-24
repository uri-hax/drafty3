import { createTheme } from "@mui/material/styles";

// the one font stack for the whole UI: every font is monospaced
export const monoFont = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, Liberation Mono, Courier New, monospace";

// the one color palette for the whole UI (dark). Components take their colors from here rather than their
// own hex codes. The Astro pages can't import this, so Layout.astro and App.css repeat these values as
// CSS variables: keep them in step.
export const colors = {
  bg: "#0d1117", // the page and the grid
  surface: "#161b22", // the top bar, panels, footers, cards, grid headers
  surfaceAlt: "#1c2129", // every other grid row, chips
  raised: "#21262d", // inputs and hovered things
  border: "#30363d",
  borderStrong: "#484f58",

  text: "#e6edf3",
  textMuted: "#9da7b3",
  textFaint: "#6e7681", // disabled

  // the brand blue is #0095da (blueText). Filled buttons use a deeper shade of it so white labels stay
  // readable (4.5:1); everything drawn in blue on the dark backgrounds uses the brand blue itself (5.2:1)
  blue: "#007db8", // filled buttons with white text
  blueHover: "#0070a3",
  blueText: "#0095da", // the brand blue: text, outlines, icons, focus
  blueTint: "rgba(0, 149, 218, 0.14)", // hover behind blue-outlined things
  blueSelected: "#083549", // a chosen value, and value bubbles in the grid

  success: "#3fb950",
};

// MUI picks its own font (Roboto) and light colors unless told otherwise, including in tooltips, alerts,
// snackbars, and popups it renders outside the page's elements
export const theme = createTheme({
  typography: { fontFamily: monoFont },
  palette: {
    mode: "dark",
    primary: { main: colors.blue, contrastText: "#ffffff" },
    success: { main: colors.success },
    background: { default: colors.bg, paper: colors.surface },
    text: { primary: colors.text, secondary: colors.textMuted, disabled: colors.textFaint },
    divider: colors.border,
  },
  components: {
    // the dark-mode paper overlay tints surfaces gray; the palette already sets them
    MuiPaper: { styleOverrides: { root: { backgroundImage: "none" } } },
    // dark mode would draw snackbars light, as an inverse of the page
    MuiSnackbarContent: {
      styleOverrides: {
        root: { backgroundColor: colors.raised, color: colors.text, border: `1px solid ${colors.border}` },
      },
    },
    // suggestion lists match the cell panel's text size instead of MUI's larger default
    MuiAutocomplete: { styleOverrides: { option: { fontSize: 13 }, noOptions: { fontSize: 13 } } },
    MuiTooltip: {
      styleOverrides: {
        tooltip: { backgroundColor: colors.raised, color: colors.text, border: `1px solid ${colors.border}` },
        arrow: { color: colors.raised },
      },
    },
  },
});
