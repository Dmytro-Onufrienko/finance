import { echarts } from "./setup";
import { registerTheme, THEME } from "./theme";

// Contract with Go (ui.Chart / ui.ChartData): values are display-ready,
// computed on the server. TS only formats and renders.
export interface ChartData {
  labels: string[];
  series: { name: string; values: number[] }[];
  unit?: string;
  stacked?: boolean;
  fitYAxis?: boolean;
  step?: boolean;
}

type Kind = "bar" | "line" | "pie";

const instances = new Map<HTMLElement, { chart: echarts.ECharts; ro: ResizeObserver }>();
let themed = false;

const fmt = new Intl.NumberFormat("uk-UA", { maximumFractionDigits: 2 });

function buildOptions(kind: Kind, d: ChartData): echarts.EChartsCoreOption {
  const unit = d.unit ? ` ${d.unit}` : "";
  const valueFormatter = (v: unknown): string => (typeof v === "number" ? fmt.format(v) + unit : String(v));
  // richText: tooltip is drawn inside the SVG — the HTML tooltip would need
  // inline style="" attributes, which our CSP forbids.
  const tooltip = { renderMode: "richText", valueFormatter };

  if (kind === "pie") {
    const s = d.series[0];
    return {
      tooltip: { ...tooltip, trigger: "item" },
      legend: { bottom: 0, icon: "circle" },
      series: [
        {
          type: "pie",
          name: s?.name ?? "",
          radius: ["55%", "80%"],
          itemStyle: { borderColor: "transparent", borderRadius: 6 },
          label: { show: false },
          data: d.labels.map((name, i) => ({ name, value: s?.values[i] ?? 0 })),
        },
      ],
    };
  }
  return {
    tooltip: { ...tooltip, trigger: "axis" },
    legend: { top: 0, right: 0, icon: "roundRect", show: d.series.length > 1 },
    grid: { left: 8, right: 8, top: d.series.length > 1 ? 40 : 16, bottom: 8 },
    xAxis: { type: "category", data: d.labels, boundaryGap: kind === "bar" },
    yAxis: { type: "value", scale: d.fitYAxis === true, axisLabel: { formatter: (v: number) => fmt.format(v) } },
    series: d.series.map((s) => ({
      type: kind,
      name: s.name,
      data: s.values,
      smooth: kind === "line" && d.step !== true,
      step: kind === "line" && d.step === true ? "end" : undefined,
      stack: d.stacked === true ? "total" : undefined,
      showSymbol: false,
      barMaxWidth: 28,
      itemStyle: kind === "bar" ? { borderRadius: [6, 6, 0, 0] } : undefined,
    })),
  };
}

function init(el: HTMLElement): void {
  if (instances.has(el)) return;
  const kind = el.dataset.chart as Kind;
  let data: ChartData;
  try {
    data = JSON.parse(el.dataset.options ?? "{}") as ChartData;
  } catch (err) {
    console.error("chart: bad data-options", el.id, err);
    return;
  }
  if (!themed) {
    registerTheme();
    themed = true;
  }
  const chart = echarts.init(el, THEME, { renderer: "svg" });
  chart.setOption(buildOptions(kind, data));
  const ro = new ResizeObserver(() => chart.resize());
  ro.observe(el);
  instances.set(el, { chart, ro });
}

function dispose(el: HTMLElement): void {
  const inst = instances.get(el);
  if (!inst) return;
  inst.ro.disconnect();
  inst.chart.dispose();
  instances.delete(el);
}

function charts(root: ParentNode): HTMLElement[] {
  const found = Array.from(root.querySelectorAll<HTMLElement>("[data-chart]"));
  if (root instanceof HTMLElement && root.matches("[data-chart]")) found.push(root);
  return found;
}

export function initCharts(root: ParentNode = document): void {
  charts(root).forEach(init);
}

export function disposeCharts(root: ParentNode): void {
  charts(root).forEach(dispose);
}
