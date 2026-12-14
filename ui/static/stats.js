(function () {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const number = new Intl.NumberFormat();
  let loading = false;
  let refreshTimer = 0;

  function set(id, value) {
    const element = $(id);
    if (element) element.textContent = value;
  }

  function integer(value) {
    return number.format(Math.max(0, Math.round(value || 0)));
  }

  function percent(value) {
    return `${Number(value || 0).toFixed(1)}%`;
  }

  function milliseconds(value) {
    const ms = Number(value || 0);
    if (ms <= 0) return "0 ms";
    if (ms < 1) return "<1 ms";
    if (ms < 1000) return `${Math.round(ms)} ms`;
    if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`;
    return `${(ms / 60000).toFixed(1)} min`;
  }

  function minutes(value) {
    const min = Number(value || 0);
    if (min <= 0) return "0 min";
    if (min < 1) return `${Math.round(min * 60)} s`;
    if (min < 60) return `${min.toFixed(1)} min`;
    return `${(min / 60).toFixed(1)} h`;
  }

  function uptime(seconds) {
    let value = Math.max(0, Math.round(seconds || 0));
    const days = Math.floor(value / 86400);
    value %= 86400;
    const hours = Math.floor(value / 3600);
    value %= 3600;
    const mins = Math.floor(value / 60);
    if (days > 0) return `${days}d ${hours}h`;
    if (hours > 0) return `${hours}h ${mins}m`;
    if (mins > 0) return `${mins}m ${value % 60}s`;
    return `${value}s`;
  }

  function timeOf(value) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return "now";
    return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  }

  function renderSeries(series) {
    const chart = $("series-chart");
    chart.replaceChildren();
    const values = Array.isArray(series) ? series : [];
    const max = Math.max(1, ...values.map((point) => Number(point.requests) || 0));
    let total = 0;
    values.forEach((point) => {
      const count = Number(point.requests) || 0;
      total += count;
      const bar = document.createElement("span");
      const height = count > 0 ? Math.max(5, (count / max) * 100) : 2;
      bar.style.height = `${height}%`;
      if (count > 0) bar.classList.add("has-traffic");
      bar.title = `${timeOf(point.minute * 1000)} · ${count} request${count === 1 ? "" : "s"}`;
      chart.appendChild(bar);
    });
    chart.classList.toggle("is-empty", total === 0);
    chart.setAttribute("aria-label", `Requests per minute over the last 30 minutes; ${total} total requests.`);
    set("series-total", `${integer(total)} in 30 min`);
  }

  function render(data) {
    const queue = data.queue || {};
    const waiting = Number(queue.waiting) || 0;
    set("kpi-queue", integer(waiting));

    const requests = data.requests || {};
    const completed = Number(requests.completed) || 0;
    const failed = Number(requests.failed) || 0;
    const finished = completed + failed;
    set("kpi-success", finished ? percent(requests.success_rate_pct) : "—");

    const latency = data.latency || {};
    const endToEnd = latency.end_to_end_ms || {};
    const latencySamples = Number(latency.samples) || 0;
    set("kpi-p95", latencySamples ? milliseconds(endToEnd.p95) : "—");
    set("kpi-uptime", uptime(data.uptime_seconds));

    const resources = data.resources || {};
    const container = resources.container || {};
    const cpu = Number(container.cpu_percent) || 0;
    const memory = Number(container.memory_mb) || 0;
    const memoryLimit = Number(container.memory_limit_mb) || 0;
    set("cpu-value", percent(cpu));
    $("cpu-bar").style.width = `${Math.min(100, cpu)}%`;
    set("memory-value", memoryLimit ? `${Math.round(memory)} / ${Math.round(memoryLimit)} MB` : `${Math.round(memory)} MB`);
    $("memory-bar").style.width = `${memoryLimit ? Math.min(100, (memory / memoryLimit) * 100) : 0}%`;

    set("requests-total", integer(requests.total));
    set("requests-completed", integer(completed));
    set("requests-failed", integer(failed));
    set("requests-rejected", integer(Object.values(requests.rejected || {}).reduce((sum, value) => sum + (Number(value) || 0), 0)));
    set("requests-minute", `${(Number(requests.per_minute) || 0).toFixed(2)} req/min`);

    const queueLatency = latency.queue_ms || {};
    const processing = latency.processing_ms || {};
    set("queue-p50", latencySamples ? milliseconds(queueLatency.p50) : "—");
    set("queue-p95", latencySamples ? milliseconds(queueLatency.p95) : "—");
    set("proc-p50", latencySamples ? milliseconds(processing.p50) : "—");
    set("proc-p95", latencySamples ? milliseconds(processing.p95) : "—");
    set("e2e-p50", latencySamples ? milliseconds(endToEnd.p50) : "—");
    set("e2e-p95", latencySamples ? milliseconds(endToEnd.p95) : "—");
    set("rtf", latency.rtf ? `${Number(latency.rtf).toFixed(1)}× real time` : "—");

    const audio = data.audio || {};
    set("audio-minutes", minutes(audio.minutes));
    set("audio-clips", integer(audio.clips));
    set("audio-avg", Number(audio.clips) ? milliseconds((Number(audio.avg_seconds) || 0) * 1000) : "—");
    set("audio-longest", Number(audio.clips) ? milliseconds((Number(audio.longest_seconds) || 0) * 1000) : "—");

    renderSeries(data.series);
  }

  async function load() {
    if (loading) return;
    loading = true;
    try {
      const response = await fetch("/api/stats", { cache: "no-store" });
      if (!response.ok) throw new Error("stats unavailable");
      render(await response.json());
      set("error-live", "");
    } catch (error) {
      set("error-live", "Stats are temporarily unavailable.");
    } finally {
      loading = false;
    }
  }

  const REFRESH_MS = 5000;

  function startRefresh() {
    if (!refreshTimer) refreshTimer = window.setInterval(load, REFRESH_MS);
  }

  function stopRefresh() {
    window.clearInterval(refreshTimer);
    refreshTimer = 0;
  }

  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      stopRefresh();
    } else {
      load();
      startRefresh();
    }
  });
  window.addEventListener("online", load);
  window.addEventListener("pageshow", () => {
    load();
    startRefresh();
  });
  window.addEventListener("pagehide", stopRefresh);
  load();
  startRefresh();
})();
