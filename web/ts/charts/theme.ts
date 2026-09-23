import { echarts } from "./setup";

export const THEME = "finance";

// Reads design tokens from CSS variables so charts match the UI.
export function registerTheme(): void {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string): string => css.getPropertyValue(name).trim();
  const text = v("--text");
  const muted = v("--text-muted");
  const border = v("--border");
  const axis = {
    axisLine: { lineStyle: { color: border } },
    axisTick: { show: false },
    axisLabel: { color: muted },
    splitLine: { lineStyle: { color: border, type: "dashed" } },
  };
  echarts.registerTheme(THEME, {
    color: [v("--accent"), v("--violet"), v("--info"), v("--warning"), v("--danger")],
    backgroundColor: "transparent",
    textStyle: { color: text, fontFamily: "Inter, system-ui, sans-serif" },
    legend: { textStyle: { color: muted } },
    tooltip: {
      backgroundColor: v("--surface-2"),
      borderColor: border,
      textStyle: { color: text },
    },
    categoryAxis: axis,
    valueAxis: axis,
  });
}
