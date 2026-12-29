import { escapeHTML, request } from "../api.js";
import { fetchRuns } from "../api.js";
import { icon } from "../icons.js";
import { currentLanguage, localizedText, t } from "../i18n.js";
import { formatTokenCompact, formatTokenText } from "../token_format.js";

const usageRanges = ["24h", "7d", "30d"];

export async function renderUsage(root) {
  let selectedRange = "7d";
  let disposed = false;
  const renderShell = () => {
    root.innerHTML = `
      <section class="usage-page" aria-labelledby="usagePageTitle">
        <header class="usage-hero panel">
          <div class="usage-hero-copy">
            <span class="usage-hero-icon">${icon("chart-column")}</span>
            <div>
              <h2 id="usagePageTitle">${escapeHTML(t("usage.title"))}</h2>
              <p>${escapeHTML(t("usage.help"))}</p>
            </div>
          </div>
          <div class="usage-hero-actions">
            <span class="usage-balance" data-usage-balance hidden></span>
            <div class="usage-range-switch" role="group" aria-label="${escapeHTML(t("usage.rangeLabel"))}">
            ${usageRanges.map(value => `<button type="button" data-usage-range="${value}" class="${value === selectedRange ? "active" : ""}" aria-pressed="${value === selectedRange ? "true" : "false"}">${escapeHTML(t(`usage.range.${value}`))}</button>`).join("")}
            </div>
          </div>
        </header>
        <div class="usage-loading panel">${escapeHTML(t("common.loading"))}</div>
      </section>`;
    bindRangeButtons();
  };
  const bindRangeButtons = () => {
    root.querySelectorAll("[data-usage-range]").forEach(button => {
      button.addEventListener("click", () => {
        const next = button.dataset.usageRange || "7d";
        if (next === selectedRange) return;
        selectedRange = next;
        load().catch(() => {});
      });
    });
  };
  const load = async () => {
    renderShell();
    try {
      const [usage, billing] = await Promise.all([
        request(`/api/usage?range=${encodeURIComponent(selectedRange)}`),
        request("/api/usage/billing").catch(() => ({ available: false }))
      ]);
      if (disposed) return;
      const page = root.querySelector(".usage-page");
      renderUsageData(page, usage);
      renderUsageBalance(page, billing);
    } catch (error) {
      if (disposed) return;
      const loading = root.querySelector(".usage-loading");
      if (loading) loading.innerHTML = `<strong>${escapeHTML(t("common.errorTitle"))}</strong><span>${escapeHTML(localizedText(error?.message || String(error || "")))}</span>`;
    }
  };
  const dispose = () => { disposed = true; };
  window.addEventListener("goflow:view-dispose", dispose, { once: true });
  await load();
}

function renderUsageData(page, usage = {}) {
  if (!page) return;
  const loading = page.querySelector(".usage-loading");
  loading?.remove();
  page.querySelectorAll("[data-usage-range]").forEach(button => {
    const active = button.dataset.usageRange === usage.range;
    button.classList.toggle("active", active);
    button.setAttribute("aria-pressed", active ? "true" : "false");
  });
  const lifetime = usage.lifetime || {};
  const period = usage.period || {};
  const metrics = [
    ["database", t("usage.metric.lifetime"), formatTokenText(lifetime.total_tokens, t("chat.tokens")), t("usage.metric.lifetimeHelp")],
    ["activity", t("usage.metric.period"), formatTokenText(period.total_tokens, t("chat.tokens")), t("usage.metric.periodHelp")],
    ["arrow-up", t("usage.metric.prompt"), formatTokenText(period.prompt_tokens, t("chat.tokens")), t("usage.metric.promptHelp")],
    ["sparkles", t("usage.metric.output"), formatTokenText(period.output_tokens, t("chat.tokens")), t("usage.metric.outputHelp")],
    ["history", t("usage.metric.cached"), formatTokenText(period.cached_tokens, t("chat.tokens")), `${formatPercent(period.cache_hit_rate)} · ${t("usage.metric.cachedHelp")}`],
    ["wallet", t("usage.metric.cost"), formatCost(period.estimated_cost, period.cost_currency), `${period.cost_currency || "CNY"} · ${t("usage.metric.costHelp")}`],
    ["bot", t("usage.metric.calls"), formatInteger(period.model_calls), `${formatInteger(period.runs)} ${t("usage.runs")}`]
  ];
  const dashboard = document.createElement("div");
  dashboard.className = "usage-dashboard";
  dashboard.innerHTML = `
    <section class="usage-metrics" aria-label="${escapeHTML(t("usage.metricsTitle"))}">
      ${metrics.map(([iconName, label, value, help]) => `
        <article class="usage-metric panel">
          <span class="usage-metric-icon">${icon(iconName)}</span>
          <span>${escapeHTML(label)}</span>
          <strong>${escapeHTML(value)}</strong>
          <small>${escapeHTML(help)}</small>
        </article>`).join("")}
    </section>
    <section class="usage-chart-grid">
      <article class="usage-chart-card panel usage-chart-wide">
        ${usageChartHeader(t("usage.trendTitle"), t("usage.trendHelp"), [
          ["total", t("usage.legend.total")],
          ["input", t("usage.legend.input")],
          ["cached", t("usage.legend.cached")],
          ["output", t("usage.legend.output")]
        ], "trend")}
        ${renderTrendChart(usage.buckets || [], usage.bucket_unit)}
      </article>
      <article class="usage-chart-card panel usage-chart-wide">
        ${usageChartHeader(t("usage.compositionTitle"), t("usage.compositionHelp"), [
          ["uncached", t("usage.legend.uncached")],
          ["cached", t("usage.legend.cached")],
          ["output", t("usage.legend.output")]
        ], "composition")}
        ${renderCompositionChart(usage.buckets || [], usage.bucket_unit)}
      </article>
      <article class="usage-chart-card panel usage-agent-card">
        ${usageChartHeader(t("usage.agentTitle"), t("usage.agentHelp"), [], "agents")}
        ${renderAgentUsage(usage.agents || [])}
      </article>
      <article class="usage-chart-card panel usage-summary-card">
        ${usageChartHeader(t("usage.summaryTitle"), t("usage.summaryHelp"), [], "summary")}
        ${renderUsageSummary(usage)}
      </article>
    </section>`;
  page.appendChild(dashboard);
  const costCard = renderCostTrendCard(usage.buckets || [], usage.bucket_unit);
  if (costCard) dashboard.querySelector(".usage-chart-grid")?.appendChild(costCard);
  const stageCost = renderStageCostCard(usage.tasks || []);
  if (stageCost) dashboard.querySelector(".usage-chart-grid")?.appendChild(stageCost);
  const tasks = renderUsageTasks(usage.tasks || []);
  if (tasks) page.appendChild(tasks);
  bindUsageLegendToggles(page);
  bindUsageChartTooltips(page, usage.buckets || [], usage.bucket_unit);
}

function usageChartHeader(title, help, legends, chartID) {
  return `<header class="usage-chart-head"><div><h3>${escapeHTML(title)}</h3><p>${escapeHTML(help)}</p></div>${legends.length ? `<div class="usage-legend" data-usage-legend="${escapeHTML(chartID)}">${legends.map(([tone, label]) => `<button type="button" class="${tone}" data-usage-series="${tone}" aria-pressed="true" title="${escapeHTML(t("usage.legendToggle", { series: label }))}"><i></i>${escapeHTML(label)}</button>`).join("")}</div>` : ""}</header>`;
}

function renderTrendChart(buckets, unit) {
  if (!buckets.length || !buckets.some(item => Number(item.total_tokens || 0) > 0)) return usageEmptyChart();
  const width = 960;
  const height = 286;
  const left = 62;
  const right = 24;
  const top = 24;
  const bottom = 46;
  const plotWidth = width - left - right;
  const plotHeight = height - top - bottom;
  const max = Math.max(1, ...buckets.map(item => Number(item.total_tokens || 0)));
  const slot = plotWidth / Math.max(1, buckets.length);
  const point = (value, index) => {
    const x = left + slot * (index + .5);
    const y = top + plotHeight - plotHeight * Number(value || 0) / max;
    return [x, y];
  };
  const totalPoints = buckets.map((item, index) => point(item.total_tokens, index));
  const inputPoints = buckets.map((item, index) => point(item.prompt_tokens, index));
  const cachedPoints = buckets.map((item, index) => point(item.cached_tokens, index));
  const outputPoints = buckets.map((item, index) => point(item.output_tokens, index));
  const line = points => points.map((item, index) => `${index ? "L" : "M"}${item[0].toFixed(1)},${item[1].toFixed(1)}`).join(" ");
  const area = `${line(totalPoints)} L${totalPoints.at(-1)[0].toFixed(1)},${(top + plotHeight).toFixed(1)} L${totalPoints[0][0].toFixed(1)},${(top + plotHeight).toFixed(1)} Z`;
  const ticks = chartTickIndices(buckets.length);
  return `<div class="usage-svg-shell" data-usage-chart="trend"><svg class="usage-chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="${escapeHTML(t("usage.trendTitle"))}">
    <defs><linearGradient id="usageTrendArea" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="currentColor" stop-opacity=".2"/><stop offset="1" stop-color="currentColor" stop-opacity=".02"/></linearGradient></defs>
    ${[0, .25, .5, .75, 1].map(ratio => {
      const y = top + plotHeight * ratio;
      const value = max * (1 - ratio);
      return `<line x1="${left}" y1="${y}" x2="${width - right}" y2="${y}" class="grid"/><text x="${left - 10}" y="${y + 4}" text-anchor="end">${escapeHTML(formatTokenCompact(value))}</text>`;
    }).join("")}
    <path d="${area}" class="usage-area" data-usage-plot-series="total"/>
    <path d="${line(totalPoints)}" class="usage-line total" data-usage-plot-series="total"/>
    <path d="${line(inputPoints)}" class="usage-line input" data-usage-plot-series="input"/>
    <path d="${line(cachedPoints)}" class="usage-line cached" data-usage-plot-series="cached"/>
    <path d="${line(outputPoints)}" class="usage-line output" data-usage-plot-series="output"/>
    ${totalPoints.map((item, index) => `<circle cx="${item[0]}" cy="${item[1]}" r="3.5" class="usage-point" data-usage-plot-series="total"><title>${escapeHTML(bucketTooltip(buckets[index]))}</title></circle>`).join("")}
    <line x1="0" y1="${top}" x2="0" y2="${top + plotHeight}" class="usage-hover-line"/>
    ${totalPoints.map((item, index) => `<rect x="${(left + slot * index).toFixed(1)}" y="${top}" width="${slot.toFixed(1)}" height="${plotHeight}" class="usage-hit-target" data-bucket-index="${index}" data-chart-x="${item[0].toFixed(1)}" tabindex="0" aria-label="${escapeHTML(bucketTooltip(buckets[index]))}"/>`).join("")}
    ${ticks.map(index => `<text x="${totalPoints[index][0]}" y="${height - 17}" text-anchor="middle">${escapeHTML(bucketLabel(buckets[index].start, unit))}</text>`).join("")}
  </svg><div class="usage-chart-tooltip hidden" role="status"></div></div>`;
}

function renderCompositionChart(buckets, unit) {
  if (!buckets.length || !buckets.some(item => Number(item.total_tokens || 0) > 0)) return usageEmptyChart();
  const width = 960;
  const height = 270;
  const left = 54;
  const right = 22;
  const top = 20;
  const bottom = 46;
  const plotHeight = height - top - bottom;
  const plotWidth = width - left - right;
  const max = Math.max(1, ...buckets.map(item => Number(item.total_tokens || 0)));
  const slot = plotWidth / buckets.length;
  const barWidth = Math.max(7, Math.min(buckets.length <= 10 ? 68 : 32, slot * .62));
  const ticks = chartTickIndices(buckets.length);
  return `<div class="usage-svg-shell" data-usage-chart="composition"><svg class="usage-chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="${escapeHTML(t("usage.compositionTitle"))}">
    ${[0, .5, 1].map(ratio => {
      const y = top + plotHeight * ratio;
      return `<line x1="${left}" y1="${y}" x2="${width - right}" y2="${y}" class="grid"/><text x="${left - 9}" y="${y + 4}" text-anchor="end">${escapeHTML(formatTokenCompact(max * (1 - ratio)))}</text>`;
    }).join("")}
    ${buckets.map((item, index) => Number(item.total_tokens || 0) > 0 ? `<rect x="${(left + slot * index + (slot - barWidth) / 2).toFixed(1)}" y="${top}" width="${barWidth.toFixed(1)}" height="${plotHeight}" rx="4" class="usage-bar-slot"/>` : "").join("")}
    ${buckets.map((item, index) => {
      const prompt = Math.max(0, Number(item.prompt_tokens || 0));
      const cached = Math.min(prompt, Math.max(0, Number(item.cached_tokens || 0)));
      const uncached = Math.max(0, prompt - cached);
      const output = Math.max(0, Number(item.output_tokens || 0));
      const x = left + slot * index + (slot - barWidth) / 2;
      let y = top + plotHeight;
      return [["uncached", uncached], ["cached", cached], ["output", output]].map(([tone, value]) => {
        const barHeight = plotHeight * value / max;
        y -= barHeight;
        return `<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${barWidth.toFixed(1)}" height="${Math.max(0, barHeight).toFixed(1)}" rx="2" class="usage-bar ${tone}" data-usage-plot-series="${tone}"><title>${escapeHTML(bucketTooltip(item))}</title></rect>`;
      }).join("");
    }).join("")}
    <line x1="0" y1="${top}" x2="0" y2="${top + plotHeight}" class="usage-hover-line"/>
    ${buckets.map((item, index) => `<rect x="${(left + slot * index).toFixed(1)}" y="${top}" width="${slot.toFixed(1)}" height="${plotHeight}" class="usage-hit-target" data-bucket-index="${index}" data-chart-x="${(left + slot * index + slot / 2).toFixed(1)}" tabindex="0" aria-label="${escapeHTML(bucketTooltip(item))}"/>`).join("")}
    ${ticks.map(index => `<text x="${(left + slot * index + slot / 2).toFixed(1)}" y="${height - 16}" text-anchor="middle">${escapeHTML(bucketLabel(buckets[index].start, unit))}</text>`).join("")}
  </svg><div class="usage-chart-tooltip hidden" role="status"></div><p class="usage-chart-note">${escapeHTML(t("usage.cacheWriteUnavailable"))}</p></div>`;
}

function bindUsageLegendToggles(page) {
  page.querySelectorAll(".usage-legend [data-usage-series]").forEach(button => {
    button.addEventListener("click", () => {
      const active = button.getAttribute("aria-pressed") !== "false";
      button.setAttribute("aria-pressed", active ? "false" : "true");
      button.classList.toggle("inactive", active);
      const card = button.closest(".usage-chart-card");
      const series = button.dataset.usageSeries || "";
      card?.querySelectorAll(`[data-usage-plot-series="${series}"]`).forEach(node => node.classList.toggle("series-hidden", active));
    });
  });
}

function bindUsageChartTooltips(page, buckets, unit) {
  page.querySelectorAll("[data-usage-chart]").forEach(shell => {
    const tooltip = shell.querySelector(".usage-chart-tooltip");
    const hoverLine = shell.querySelector(".usage-hover-line");
    if (!tooltip) return;
    const hide = () => {
      tooltip.classList.add("hidden");
      hoverLine?.classList.remove("active");
    };
    const show = (target, event) => {
      const index = Number(target?.dataset.bucketIndex);
      const bucket = buckets[index];
      if (!bucket) return;
      tooltip.innerHTML = usageTooltipHTML(bucket, unit, activeUsageSeries(shell), shell.dataset.usageChart || "");
      tooltip.classList.remove("hidden");
      if (hoverLine) {
        const x = Number(target.dataset.chartX || 0);
        hoverLine.setAttribute("x1", String(x));
        hoverLine.setAttribute("x2", String(x));
        hoverLine.classList.add("active");
      }
      const shellRect = shell.getBoundingClientRect();
      const targetRect = target.getBoundingClientRect();
      const pointerX = Number(event?.clientX || 0) || targetRect.left + targetRect.width / 2;
      const pointerY = Number(event?.clientY || 0) || targetRect.top + 24;
      const width = tooltip.offsetWidth || 230;
      const left = Math.max(10, Math.min(shellRect.width - width - 10, pointerX - shellRect.left + 12));
      const top = Math.max(10, Math.min(shellRect.height - tooltip.offsetHeight - 10, pointerY - shellRect.top - 18));
      tooltip.style.left = `${left}px`;
      tooltip.style.top = `${top}px`;
    };
    shell.querySelectorAll(".usage-hit-target").forEach(target => {
      target.addEventListener("pointerenter", event => show(target, event));
      target.addEventListener("pointermove", event => show(target, event));
      target.addEventListener("pointerleave", hide);
      target.addEventListener("focus", event => show(target, event));
      target.addEventListener("blur", hide);
    });
  });
}

function activeUsageSeries(shell) {
  const active = new Set();
  shell.closest(".usage-chart-card")?.querySelectorAll(".usage-legend [data-usage-series]").forEach(button => {
    if (button.getAttribute("aria-pressed") !== "false") active.add(button.dataset.usageSeries || "");
  });
  return active;
}

function usageTooltipHTML(bucket, unit, active, chartType) {
  const prompt = Math.max(0, Number(bucket.prompt_tokens || 0));
  const cached = Math.min(prompt, Math.max(0, Number(bucket.cached_tokens || 0)));
  const enabled = key => active?.has(key) === true;
  const rows = [
    ["total", "total", t("usage.tooltip.total"), formatTokenText(bucket.total_tokens, t("chat.tokens")), chartType === "composition" || enabled("total")],
    ["input", "input", t("usage.tooltip.input"), formatTokenText(prompt, t("chat.tokens")), chartType === "composition" || enabled("input")],
    ["uncached", "input", t("usage.tooltip.uncached"), formatTokenText(prompt - cached, t("chat.tokens")), chartType === "composition" ? enabled("uncached") : enabled("input")],
    ["cached", "cached", t("usage.tooltip.cacheHit"), formatTokenText(cached, t("chat.tokens")), enabled("cached")],
    ["cached", "neutral", t("usage.tooltip.cacheWrite"), t("usage.notReported"), enabled("cached")],
    ["output", "output", t("usage.tooltip.output"), formatTokenText(bucket.output_tokens, t("chat.tokens")), enabled("output")],
    ["cached", "cached", t("usage.tooltip.cacheRate"), formatPercent(bucket.cache_hit_rate), enabled("cached")],
    ["neutral", "neutral", t("usage.tooltip.calls"), formatInteger(bucket.model_calls), true]
  ].filter(item => item[4]);
  return `<strong>${escapeHTML(bucketLabel(bucket.start, unit))}</strong><dl>${rows.map(([, tone, label, value]) => `<div><dt><i class="usage-tooltip-dot ${tone}"></i>${escapeHTML(label)}</dt><dd>${escapeHTML(value)}</dd></div>`).join("")}</dl>`;
}

function renderAgentUsage(agents) {
  if (!agents.length) return `<div class="usage-empty">${escapeHTML(t("usage.empty"))}</div>`;
  const max = Math.max(1, ...agents.map(item => Number(item.total_tokens || 0)));
  return `<div class="usage-agent-list">${agents.slice(0, 10).map(item => {
    const percent = Math.max(2, Number(item.total_tokens || 0) / max * 100);
    const label = localizedText(item.agent_id || t("usage.unknownAgent"));
    return `<div class="usage-agent-row"><div><strong>${escapeHTML(label)}</strong><span>${escapeHTML(formatTokenText(item.total_tokens, t("chat.tokens")))}</span></div><div class="usage-agent-track"><i style="width:${percent.toFixed(2)}%"></i></div><small>${escapeHTML(t("usage.agentMeta", { calls: formatInteger(item.model_calls), rate: formatPercent(item.cache_hit_rate) }))}</small></div>`;
  }).join("")}</div>`;
}

function renderUsageSummary(usage) {
  const period = usage.period || {};
  const lifetime = usage.lifetime || {};
  const coverage = usage.coverage || {};
  const rows = [
    [t("usage.summaryLifetime"), formatTokenText(lifetime.total_tokens, t("chat.tokens"))],
    [t("usage.summaryPeriod"), formatTokenText(period.total_tokens, t("chat.tokens"))],
    [t("usage.summaryCalls"), formatInteger(lifetime.model_calls)],
    [t("usage.summaryRuns"), formatInteger(lifetime.runs)],
    [t("usage.summaryCacheRate"), formatPercent(lifetime.cache_hit_rate)],
    [t("usage.summaryCoverage"), coverage.earliest_at ? `${formatUsageDate(coverage.earliest_at)} — ${formatUsageDate(coverage.latest_at)}` : t("common.none")]
  ];
  return `<dl class="usage-summary-list">${rows.map(([label, value]) => `<div><dt>${escapeHTML(label)}</dt><dd>${escapeHTML(value)}</dd></div>`).join("")}</dl><p class="usage-coverage-note">${escapeHTML(t("usage.coverageHelp"))}</p>`;
}

function usageEmptyChart() {
  return `<div class="usage-empty">${escapeHTML(t("usage.empty"))}</div>`;
}

function chartTickIndices(length) {
  if (length <= 1) return [0];
  const count = Math.min(6, length);
  return [...new Set(Array.from({ length: count }, (_, index) => Math.round(index * (length - 1) / (count - 1))))];
}

function bucketLabel(value, unit) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value || "-";
  return new Intl.DateTimeFormat(currentLanguage() === "zh" ? "zh-CN" : undefined, unit === "hour" ? { hour: "2-digit", minute: "2-digit" } : { month: "2-digit", day: "2-digit" }).format(date);
}

function bucketTooltip(bucket = {}) {
  return `${formatUsageDate(bucket.start)} · ${t("usage.legend.total")} ${formatTokenCompact(bucket.total_tokens)} · ${t("usage.legend.cached")} ${formatTokenCompact(bucket.cached_tokens)}`;
}

function formatUsageDate(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value || "-";
  return new Intl.DateTimeFormat(currentLanguage() === "zh" ? "zh-CN" : undefined, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(date);
}

function formatPercent(value) {
  const number = Number(value || 0);
  if (!Number.isFinite(number) || number <= 0) return "0%";
  return `${(Math.min(1, number) * 100).toFixed(1).replace(/\.0$/, "")}%`;
}

function formatInteger(value) {
  const number = Number(value || 0);
  return Number.isFinite(number) ? new Intl.NumberFormat().format(number) : "0";
}

function renderUsageBalance(page, billing = {}) {
  const target = page?.querySelector("[data-usage-balance]");
  if (!target) return;
  const balances = Array.isArray(billing?.balances) ? billing.balances : [];
  const primary = balances[0];
  if (!billing?.available || !primary) {
    target.hidden = true;
    return;
  }
  const symbol = String(primary.currency || "CNY").toUpperCase() === "CNY" ? "¥" : "";
  target.hidden = false;
  target.innerHTML = `<small>${escapeHTML(t("usage.balanceLabel"))}</small><strong>${escapeHTML(symbol + primary.total_balance)}</strong>`;
  if (billing.fetched_at) target.title = t("usage.balanceFetched", { time: billing.fetched_at });
}

function formatCost(value, currency = "CNY") {
  const amount = Number(value || 0);
  if (!Number.isFinite(amount) || amount <= 0) return "—";
  const code = String(currency || "CNY").toUpperCase();
  const symbol = code === "CNY" ? "¥" : code === "USD" ? "$" : "";
  return `${symbol}${amount.toFixed(4)}`;
}

function renderCostTrendCard(buckets, unit) {
  if (!Array.isArray(buckets) || !buckets.some(item => Number(item.estimated_cost || 0) > 0)) return null;
  const width = 960;
  const height = 250;
  const left = 64;
  const right = 24;
  const top = 22;
  const bottom = 42;
  const plotWidth = width - left - right;
  const plotHeight = height - top - bottom;
  const max = Math.max(0.0001, ...buckets.map(item => Number(item.estimated_cost || 0)));
  const slot = plotWidth / Math.max(1, buckets.length);
  const points = buckets.map((item, index) => {
    const x = left + slot * (index + .5);
    const y = top + plotHeight - plotHeight * Number(item.estimated_cost || 0) / max;
    return [x, y];
  });
  const line = points.map((point, index) => `${index ? "L" : "M"}${point[0].toFixed(1)},${point[1].toFixed(1)}`).join(" ");
  const ticks = chartTickIndices(buckets.length);
  const card = document.createElement("article");
  card.className = "usage-chart-card panel usage-chart-wide";
  card.innerHTML = `<header class="usage-chart-head"><div><h3>${escapeHTML(t("usage.costTrendTitle"))}</h3><p>${escapeHTML(t("usage.costTrendHelp"))}</p></div></header>
    <div class="usage-svg-shell"><svg class="usage-chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="${escapeHTML(t("usage.costTrendTitle"))}">
      ${[0, .5, 1].map(ratio => {
        const y = top + plotHeight * ratio;
        return `<line x1="${left}" y1="${y}" x2="${width - right}" y2="${y}" class="grid"/><text x="${left - 10}" y="${y + 4}" text-anchor="end">¥${(max * (1 - ratio)).toFixed(3)}</text>`;
      }).join("")}
      <path d="${line}" class="usage-line total"/>
      ${points.map((point, index) => `<circle cx="${point[0].toFixed(1)}" cy="${point[1].toFixed(1)}" r="3.5" class="usage-point"><title>${escapeHTML(t("usage.costTrendPoint", { bucket: bucketLabel(buckets[index].start, unit), cost: Number(buckets[index].estimated_cost || 0).toFixed(4) }))}</title></circle>`).join("")}
      ${ticks.map(index => `<text x="${points[index][0].toFixed(1)}" y="${height - 16}" text-anchor="middle">${escapeHTML(bucketLabel(buckets[index].start, unit))}</text>`).join("")}
    </svg><div class="usage-chart-note">${escapeHTML(t("usage.costTrendNote"))}</div></div>`;
  return card;
}

function renderStageCostCard(tasks) {
  const costs = new Map();
  for (const task of tasks) {
    for (const stage of task.stages || []) {
      const key = stage.stage || "model";
      const entry = costs.get(key) || { cost: 0, calls: 0, tokens: 0, cached: 0 };
      entry.cost += Number(stage.estimated_cost || 0);
      entry.calls += Number(stage.model_calls || 0);
      entry.tokens += Number(stage.total_tokens || 0);
      entry.cached += Number(stage.cached_tokens || 0);
      costs.set(key, entry);
    }
  }
  const rows = [...costs.entries()].filter(([, entry]) => entry.cost > 0).sort((a, b) => b[1].cost - a[1].cost).slice(0, 10);
  if (!rows.length) return null;
  const max = Math.max(...rows.map(([, entry]) => entry.cost));
  const card = document.createElement("article");
  card.className = "usage-chart-card panel usage-chart-wide";
  card.innerHTML = `<header class="usage-chart-head"><div><h3>${escapeHTML(t("usage.stageCostTitle"))}</h3><p>${escapeHTML(t("usage.stageCostHelp"))}</p></div></header>
    <div class="usage-stage-cost-list">
      ${rows.map(([name, entry]) => `<div class="usage-stage-cost-row">
        <span>${escapeHTML(localizedText(name))}</span>
        <i><b style="width:${Math.max(4, entry.cost / max * 100).toFixed(1)}%"></b></i>
        <strong>${escapeHTML(formatCost(entry.cost, "CNY"))}</strong>
        <small>${escapeHTML(t("usage.stageCostMeta", { calls: formatInteger(entry.calls), tokens: formatTokenCompact(entry.tokens) }))}</small>
      </div>`).join("")}
    </div>`;
  return card;
}

function renderUsageTasks(tasks) {
  const rows = (Array.isArray(tasks) ? tasks : []).filter(task => Number(task.total_tokens || 0) > 0 || Number(task.estimated_cost || 0) > 0);
  if (!rows.length) return null;
  const section = document.createElement("section");
  section.className = "usage-tasks panel";
  section.innerHTML = `
    <header class="usage-tasks-head">
      <div>
        <h3>${escapeHTML(t("usage.taskTitle"))}</h3>
        <p>${escapeHTML(t("usage.taskHelp"))} ${escapeHTML(t("usage.taskCostNote"))}</p>
      </div>
      <span class="badge">${escapeHTML(t("usage.taskCount", { count: formatInteger(rows.length) }))}</span>
    </header>
    <div class="usage-task-columns" aria-hidden="true">
      <span>${escapeHTML(t("usage.taskColumnTask"))}</span>
      <span>${escapeHTML(t("usage.taskCalls"))}</span>
      <span>${escapeHTML(t("usage.taskInput"))}</span>
      <span>${escapeHTML(t("usage.taskOutput"))}</span>
      <span>${escapeHTML(t("usage.taskCached"))}</span>
      <span>${escapeHTML(t("usage.taskCache"))}</span>
      <span>${escapeHTML(t("usage.taskCost"))}</span>
    </div>
    <div class="usage-task-list" data-usage-task-list></div>
  `;
  const list = section.querySelector("[data-usage-task-list]");
  list.innerHTML = rows.map(task => renderUsageTask(task, false)).join("");
  return section;
}

function formatUsageCost(node, fallbackCurrency = "CNY") {
  const text = formatCost(node?.estimated_cost, node?.cost_currency || fallbackCurrency);
  if (text === "—") return text;
  return node?.cost_basis === "estimated" || node?.cost_basis === "mixed" ? `≈${text}` : text;
}

function usageTypeText(value) {
  const key = `usage.type.${String(value || "").trim()}`;
  const text = t(key);
  return text === key ? localizedText(value) : text;
}

function usageStatusText(value) {
  const key = `usage.status.${String(value || "").trim().toLowerCase()}`;
  const text = t(key);
  return text === key ? localizedText(value) : text;
}

function taskTimeText(task = {}) {
  const value = task.completed_at || task.started_at || "";
  const parsed = Date.parse(value);
  if (!Number.isFinite(parsed)) return "";
  const date = new Date(parsed);
  return ` · ${date.toLocaleDateString()} ${date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
}

function renderUsageTask(task, hidden) {
  const stages = Array.isArray(task.stages) ? task.stages : [];
  return `<details class="usage-task ${hidden ? "usage-task-hidden" : ""}">
    <summary class="usage-task-summary">
      <span class="usage-task-name">
        <strong>${escapeHTML(localizedText(task.title || task.run_id || ""))}</strong>
        <small>${escapeHTML(`${usageTypeText(task.run_type)} · ${usageStatusText(task.status)}${taskTimeText(task)}`)}</small>
      </span>
      <span class="usage-task-stat"><small>${escapeHTML(t("usage.taskCalls"))}</small><b>${escapeHTML(formatInteger(task.model_calls))}</b></span>
      <span class="usage-task-stat"><small>${escapeHTML(t("usage.taskInput"))}</small><b>${escapeHTML(formatTokenCompact(task.prompt_tokens))}</b></span>
      <span class="usage-task-stat"><small>${escapeHTML(t("usage.taskOutput"))}</small><b>${escapeHTML(formatTokenCompact(task.output_tokens))}</b></span>
      <span class="usage-task-stat"><small>${escapeHTML(t("usage.taskCached"))}</small><b>${escapeHTML(formatTokenCompact(task.cached_tokens))}</b></span>
      <span class="usage-task-stat"><small>${escapeHTML(t("usage.taskCache"))}</small><b>${escapeHTML(formatPercent(task.cache_hit_rate))}</b></span>
      <span class="usage-task-cost"><small>${escapeHTML(t("usage.taskCost"))}</small><b>${escapeHTML(formatUsageCost(task))}</b></span>
      <span class="usage-task-chevron" aria-hidden="true">›</span>
    </summary>
    <div class="usage-stage-list">
      ${stages.map(stage => `<div class="usage-stage-row">
        <span class="usage-stage-name">${escapeHTML(localizedText(stage.stage || "model"))}${stage.agent_id ? `<small>${escapeHTML(localizedText(stage.agent_id))}</small>` : ""}</span>
        <span><small>${escapeHTML(t("usage.taskCalls"))}</small><b>${escapeHTML(formatInteger(stage.model_calls))}</b></span>
        <span><small>${escapeHTML(t("usage.taskInput"))}</small><b>${escapeHTML(formatTokenCompact(stage.prompt_tokens))}</b></span>
        <span><small>${escapeHTML(t("usage.taskOutput"))}</small><b>${escapeHTML(formatTokenCompact(stage.output_tokens))}</b></span>
        <span><small>${escapeHTML(t("usage.taskCached"))}</small><b>${escapeHTML(formatTokenCompact(stage.cached_tokens))}</b></span>
        <span><small>${escapeHTML(t("usage.taskCache"))}</small><b>${escapeHTML(formatPercent(stage.cache_hit_rate))}</b></span>
        <span><small>${escapeHTML(t("usage.taskCost"))}</small><b>${escapeHTML(formatUsageCost(stage, task.cost_currency))}</b></span>
      </div>`).join("")}
    </div>
  </details>`;
}
