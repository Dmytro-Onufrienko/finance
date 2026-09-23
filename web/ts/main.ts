// Chart islands live in a lazily loaded chunk (ECharts is ~200 KB gzip):
// it is fetched only when a page actually contains [data-chart].
type Charts = typeof import("./charts/index");
let charts: Promise<Charts> | undefined;

function withCharts(root: ParentNode, fn: (c: Charts) => void): void {
  const has = root.querySelector("[data-chart]") || (root instanceof Element && root.matches("[data-chart]"));
  if (!has && !charts) return;
  charts ??= import("./charts/index");
  charts.then(fn).catch((err: unknown) => console.error("charts:", err));
}

withCharts(document, (c) => c.initCharts());

// Dispose before htmx replaces content, re-init after.
document.body.addEventListener("htmx:beforeSwap", (e) => {
  const target = (e as CustomEvent<{ target?: Element }>).detail.target;
  if (target) withCharts(target, (c) => c.disposeCharts(target));
});

document.body.addEventListener("htmx:afterSwap", (e) => {
  const target = (e as CustomEvent<{ target?: Element }>).detail.target;
  if (target) withCharts(target, (c) => c.initCharts(target));
});
