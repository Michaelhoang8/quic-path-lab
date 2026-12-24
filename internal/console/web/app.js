"use strict";

const $ = (selector) => document.querySelector(selector);
const descriptions = {
  baseline: "No injected impairment. Application writes remain paced at 3 ms.",
  delay: "Add 15 ms to each datagram after authentication, in both directions.",
  loss: "Drop each 17th ingress ordinal per direction after authentication.",
  reorder: "Hold each 9th datagram for 45 ms; later datagrams may overtake it.",
  outage: "Drop both directions from 30 to 250 ms after faults are armed.",
  blackhole:
    "Drop both directions after 30 ms. Expect all streams to time out.",
  cancel:
    "Cancel one stream after at least 32 KiB. Verify the two siblings complete.",
};
let state;
let selected;
let current;
let limit = 80;
let selectedEvent;
let loading = false;
let librarySignature = "";
const number = (value, places = 1) =>
  Number(value || 0).toLocaleString("en-CA", {
    maximumFractionDigits: places,
    minimumFractionDigits: places,
  });
const label = (value) => String(value).replaceAll("_", " ");

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}
function svg(tag, attributes, text) {
  const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [key, value] of Object.entries(attributes))
    node.setAttribute(key, String(value));
  if (text !== undefined) node.textContent = text;
  return node;
}
async function request(path, body) {
  const options =
    body === undefined
      ? {}
      : {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Lab-CSRF": state.csrf,
          },
          body: JSON.stringify(body),
        };
  const response = await fetch(path, options);
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "request_failed");
  return data;
}
function feedback(message) {
  $("#feedback").textContent = message;
}

async function refresh() {
  state = await request("/api/state");
  if (!$("#profile").options.length) {
    for (const profile of state.profiles) {
      const option = element("option", profile.label);
      option.value = profile.id;
      $("#profile").append(option);
    }
    $("#profile").value = "outage";
    $("#condition").textContent = descriptions.outage;
  }
  $("#run-count").textContent = state.runs.length;
  $("#run").disabled =
    Boolean(state.active) || state.live_used >= state.live_limit;
  $("#cancel").hidden = !state.active;
  $("#cancel").disabled =
    state.runs.find((run) => run.id === state.active)?.status === "cancelling";
  const ordered = [...state.runs].sort((a, b) => {
    const liveA = a.status !== "recorded";
    const liveB = b.status !== "recorded";
    return liveA !== liveB
      ? Number(liveB) - Number(liveA)
      : b.id.localeCompare(a.id);
  });
  const signature = ordered.map((run) => `${run.id}:${run.status}`).join("|");
  if (signature !== librarySignature) {
    librarySignature = signature;
    const scroll = $("#runs").scrollLeft;
    $("#runs").replaceChildren();
    for (const run of ordered) {
      const button = element(
        "button",
        undefined,
        `run-item${selected === run.id ? " active" : ""}`,
      );
      button.dataset.runId = run.id;
      button.setAttribute("aria-pressed", String(selected === run.id));
      button.append(element("strong", run.profile.label));
      const secondary = element("small");
      secondary.append(
        element(
          "span",
          run.result ? `${number(run.result.duration_ms, 0)} ms` : run.status,
        ),
      );
      secondary.append(
        element(
          "span",
          run.status === "recorded" ? "CAPTURED" : "THIS SESSION",
        ),
      );
      button.append(secondary);
      button.addEventListener("click", () => selectRun(run.id));
      $("#runs").append(button);
    }
    $("#runs").scrollLeft = scroll;
  }
  $("#boundary-checks").replaceChildren();
  for (const [name, passed] of Object.entries(
    state.boundary_drills?.checks || {},
  )) {
    $("#boundary-checks").append(
      element("span", `${passed ? "✓" : "×"} ${label(name)}`, "boundary-check"),
    );
  }
  if (!selected && ordered.length) {
    selected =
      ordered.find((run) => run.profile.id === "outage")?.id || ordered[0].id;
  }
}

async function selectRun(id) {
  selected = id;
  selectedEvent = undefined;
  limit = 80;
  await loadRun();
  for (const button of document.querySelectorAll(".run-item")) {
    button.classList.toggle("active", button.dataset.runId === selected);
    button.setAttribute(
      "aria-pressed",
      String(button.dataset.runId === selected),
    );
  }
}
async function loadRun() {
  if (!selected) return;
  const id = selected;
  const data = await request(`/api/runs/${id}`);
  if (selected !== id) return;
  current = data;
  render();
}
function fact(name, value, unit = "") {
  const container = element("div");
  container.append(element("span", name, "fact-label"));
  const content = element("span", value, "fact-value");
  if (unit) content.append(element("small", unit));
  container.append(content);
  return container;
}

function render() {
  const { run, events } = current;
  const result = run.result;
  $("#title").textContent = run.profile.label;
  $("#run-id").textContent = run.id;
  $("#run-type").textContent =
    run.status === "recorded" ? "RECORDED EXECUTION" : "LOCAL EXECUTION";
  const verdict = $("#verdict");
  verdict.className = "verdict";
  if (run.status === "running" || run.status === "cancelling") {
    verdict.textContent = label(run.status).toUpperCase();
    verdict.classList.add("running");
  } else if (run.status === "cancelled") {
    verdict.textContent = "RUN CANCELLED";
    verdict.classList.add("failed");
  } else {
    verdict.textContent = result?.passed ? "GATES PASSED" : "GATES FAILED";
    verdict.classList.toggle("failed", !result?.passed);
  }
  const drops = result?.network.drop_reasons || {};
  const injected = (drops.periodic_loss || 0) + (drops.blackout || 0);
  $("#facts").replaceChildren(
    fact(
      "Observed run duration",
      result ? number(result.duration_ms) : "…",
      "ms",
    ),
    fact(
      "Authenticated handshake",
      result ? number(result.handshake_ms, 2) : "…",
      "ms",
    ),
    fact("Injected datagram drops", result ? number(injected, 0) : "…"),
    fact(
      "Forward-order inversions",
      result ? number(result.network.forward_order_inversions, 0) : "…",
    ),
  );
  const maxTime = Math.max(
    result?.duration_ms || 0,
    events.at(-1)?.at_ms || 1,
    100,
  );
  renderFlight(events, maxTime, run.profile);
  renderStreams(events, maxTime, result?.streams || []);
  renderEvents();
  if (!selectedEvent) {
    showDetail(
      events.find(
        (event) =>
          event.kind === "drop" &&
          ["blackout", "periodic_loss"].includes(event.reason),
      ) || events.find((event) => event.kind === "handshake_authenticated"),
    );
  }
  renderProtocol(result);
  $("#gates").replaceChildren();
  for (const [name, passed] of Object.entries(result?.assertions || {})) {
    $("#gates").append(
      element(
        "span",
        `${passed ? "✓" : "×"} ${label(name)}`,
        passed ? "" : "fail",
      ),
    );
  }
  $("#export").hidden = !result;
  $("#export").href = `/api/runs/${run.id}/export`;
}

function renderFlight(events, maximum, profile) {
  const chart = $("#flight");
  chart.replaceChildren();
  const narrow = window.innerWidth < 600;
  const left = narrow ? 60 : 100;
  const right = narrow ? 580 : 970;
  chart.setAttribute("viewBox", narrow ? "0 0 600 240" : "0 0 1000 240");
  const x = (value) => left + (value / maximum) * (right - left);
  const armed = events.find(
    (event) => event.kind === "faults_armed",
  )?.reference_ms;
  if (
    armed !== undefined &&
    (profile.permanent || profile.blackout_duration_ms > 0)
  ) {
    const start = armed + profile.blackout_start_ms;
    const end = profile.permanent
      ? maximum
      : Math.min(maximum, start + profile.blackout_duration_ms);
    chart.append(
      svg("rect", {
        x: x(start),
        y: 25,
        width: Math.max(0, x(end) - x(start)),
        height: 180,
        class: "blackout",
      }),
    );
  }
  for (let i = 0; i <= 5; i++) {
    const position = x((maximum * i) / 5);
    chart.append(
      svg("line", {
        x1: position,
        x2: position,
        y1: 25,
        y2: 205,
        class: "grid",
      }),
    );
    chart.append(
      svg(
        "text",
        { x: position, y: 227, "text-anchor": "middle" },
        number((maximum * i) / 5, 0),
      ),
    );
  }
  for (const [direction, y] of [
    ["C → S", 75],
    ["S → C", 155],
  ]) {
    chart.append(
      svg("line", { x1: left, x2: right, y1: y, y2: y, class: "lane" }),
    );
    chart.append(svg("text", { x: narrow ? 8 : 17, y: y + 4 }, direction));
  }
  if (armed !== undefined) {
    chart.append(
      svg("line", {
        x1: x(armed),
        x2: x(armed),
        y1: 15,
        y2: 205,
        class: "armed",
      }),
    );
    chart.append(
      svg("text", { x: Math.min(x(armed) + 6, 880), y: 15 }, "faults armed"),
    );
  }
  const arrivals = new Map(
    events
      .filter((event) => event.kind === "ingress")
      .map((event) => [event.packet, event]),
  );
  for (const event of events) {
    if (event.kind !== "forwarded" && event.kind !== "drop") continue;
    const arrival = arrivals.get(event.packet);
    if (!arrival) continue;
    const lane = event.direction === "client_to_server" ? 75 : 155;
    const offset = ((event.packet % 9) - 4) * 4;
    if (event.kind === "forwarded") {
      chart.append(
        svg("line", {
          x1: x(arrival.ingress_ms),
          x2: x(event.at_ms),
          y1: lane + offset - 5,
          y2: lane + offset + 5,
          class: "flight-line",
        }),
      );
    }
    const isDrop = event.kind === "drop";
    const isCleanup =
      isDrop && !["blackout", "periodic_loss"].includes(event.reason);
    const point = svg("circle", {
      cx: x(isDrop ? arrival.ingress_ms : event.at_ms),
      cy: lane + offset,
      r: isDrop ? 2.7 : 1.6,
      class: `packet${isDrop ? " drop" : ""}${isCleanup ? " cleanup" : ""}`,
    });
    point.append(
      svg(
        "title",
        {},
        `Datagram ${event.packet} · ${label(event.kind)} · ${number(event.at_ms, 3)} ms`,
      ),
    );
    point.addEventListener("click", () => showDetail(event));
    chart.append(point);
  }
}

function renderStreams(events, maximum, results) {
  $("#streams").replaceChildren();
  const ids = [
    ...new Set(
      events
        .filter((event) => event.kind === "client_stream_started")
        .map((event) => event.stream),
    ),
  ].sort((a, b) => a - b);
  for (const id of ids) {
    const result = results.find((stream) => stream.stream_id === id);
    const progress = events.filter(
      (event) => event.kind === "client_progress" && event.stream === id,
    );
    const row = element("div", undefined, "stream-row");
    const name = element("div", `Stream ${id}`, "stream-name");
    name.append(
      element("small", result ? `fixture ${result.fixture}` : "receiving"),
    );
    row.append(name);
    const plot = svg("svg", {
      viewBox: "0 0 600 46",
      preserveAspectRatio: "none",
      class: "stream-plot",
      role: "img",
      "aria-label": `Stream ${id} received bytes over time`,
    });
    const points = [
      [0, 44],
      ...progress.map((event) => [
        (event.at_ms / maximum) * 600,
        44 - (event.total_bytes / 262144) * 40,
      ]),
    ];
    const last = points.at(-1);
    plot.append(
      svg("polygon", {
        points: [...points, [last[0], 44]]
          .map((pair) => pair.join(","))
          .join(" "),
        class: "area",
      }),
    );
    plot.append(
      svg("polyline", {
        points: points.map((pair) => pair.join(",")).join(" "),
        class: "line",
      }),
    );
    row.append(plot);
    const status = element(
      "div",
      undefined,
      `stream-status${result && !result.complete ? " error" : ""}`,
    );
    status.append(
      element(
        "div",
        `${number((result?.received_bytes ?? progress.at(-1)?.total_bytes ?? 0) / 1024, 0)} / 256 KiB`,
      ),
    );
    status.append(
      element(
        "em",
        result
          ? result.complete
            ? "SHA-256 verified"
            : label(result.error || "incomplete")
          : "receiving",
      ),
    );
    row.append(status);
    $("#streams").append(row);
  }
}

function renderEvents() {
  if (!current) return;
  const filter = $("#event-filter").value;
  const events = current.events.filter((event) => {
    if (filter === "all") return true;
    if (filter !== "fault") return event.kind === filter;
    return !["ingress", "scheduled", "forwarded", "client_progress"].includes(
      event.kind,
    );
  });
  $("#events").replaceChildren();
  for (const event of events.slice(0, limit)) {
    const row = element("tr");
    row.tabIndex = 0;
    row.dataset.sequence = event.sequence;
    const reference = event.packet
      ? `UDP ${event.packet}`
      : event.kind.includes("stream")
        ? `stream ${event.stream}`
        : "—";
    for (const value of [
      number(event.at_ms, 3),
      label(event.kind),
      reference,
      event.reason
        ? label(event.reason)
        : event.bytes
          ? `${event.bytes} B`
          : "—",
    ])
      row.append(element("td", value));
    row.classList.toggle("selected", event.sequence === selectedEvent);
    row.addEventListener("click", () => showDetail(event));
    row.addEventListener("keydown", (key) => {
      if (key.key === "Enter" || key.key === " ") {
        key.preventDefault();
        showDetail(event);
      }
    });
    $("#events").append(row);
  }
  $("#more-events").hidden = events.length <= limit;
  $("#more-events").textContent =
    `Show more · ${Math.min(limit, events.length)} / ${events.length}`;
}

function showDetail(event) {
  if (!event) return;
  selectedEvent = event.sequence;
  const list = element("dl");
  for (const [key, value] of Object.entries(event)) {
    if (
      key === "stream" &&
      !event.kind.includes("stream") &&
      event.kind !== "client_progress"
    )
      continue;
    if (key === "policy_armed" && !["scheduled", "drop"].includes(event.kind))
      continue;
    list.append(
      element("dt", label(key)),
      element(
        "dd",
        typeof value === "number" && key.endsWith("ms")
          ? number(value, 6)
          : String(value),
      ),
    );
  }
  if (event.packet) {
    const related = current.events.filter(
      (item) => item.packet === event.packet,
    );
    list.append(
      element("dt", "linked ledger sequence"),
      element(
        "dd",
        related.map((item) => `#${item.sequence} ${item.kind}`).join(" → "),
      ),
    );
  }
  $("#detail").replaceChildren(list);
  for (const row of $("#events").children)
    row.classList.toggle(
      "selected",
      Number(row.dataset.sequence) === event.sequence,
    );
}

function renderProtocol(result) {
  $("#protocol").replaceChildren();
  for (const trace of result?.traces || []) {
    const row = element("div", undefined, "protocol-row");
    row.append(element("strong", trace.endpoint));
    row.append(element("span", `${number(trace.events, 0)} events`));
    row.append(
      element(
        "span",
        `${number(trace.event_counts["recovery:packet_lost"] || 0, 0)} declared losses`,
      ),
    );
    row.append(
      element(
        "span",
        `${number(trace.event_counts["recovery:spurious_loss"] || 0, 0)} spurious`,
      ),
    );
    const link = element("a", "Sanitized qlog.gz");
    link.href = `/api/runs/${current.run.id}/traces/${encodeURIComponent(trace.path)}`;
    row.append(link);
    $("#protocol").append(row);
  }
}

$("#profile").addEventListener("change", () => {
  $("#condition").textContent = descriptions[$("#profile").value];
});
$("#event-filter").addEventListener("change", () => {
  limit = 80;
  renderEvents();
});
$("#more-events").addEventListener("click", () => {
  limit += 100;
  renderEvents();
});
$("#help-toggle").addEventListener("click", () => {
  $("#boundaries").hidden = !$("#boundaries").hidden;
  $("#help-toggle").setAttribute(
    "aria-expanded",
    String(!$("#boundaries").hidden),
  );
});
$("#run").addEventListener("click", async () => {
  $("#run").disabled = true;
  feedback("Opening isolated loopback endpoints…");
  try {
    const response = await request("/api/runs", {
      profile: $("#profile").value,
    });
    await refresh();
    await selectRun(response.id);
    feedback("Execution in progress");
  } catch (error) {
    feedback(label(error.message));
    await refresh();
  }
});
$("#cancel").addEventListener("click", async () => {
  if (!state.active) return;
  try {
    await request(`/api/runs/${state.active}/cancel`, {});
    feedback("Stopping owned sockets and workers…");
    await refresh();
  } catch (error) {
    feedback(label(error.message));
  }
});

async function poll() {
  if (loading) return;
  loading = true;
  try {
    const wasActive = state?.active;
    await refresh();
    if (!current || state.active === selected || wasActive === selected)
      await loadRun();
    if (wasActive && !state.active)
      feedback("Execution saved. Evidence is ready.");
  } catch (error) {
    feedback(label(error.message));
  } finally {
    loading = false;
  }
}
poll();
setInterval(poll, 500);
window.addEventListener("resize", () => {
  if (current) render();
});
