"use strict";

const $ = (selector) => document.querySelector(selector);
const descriptions = {
  baseline: "Nothing at all. This is how it should look.",
  delay: "Every packet is held up for 15 thousandths of a second.",
  loss: "Every 17th packet vanishes, both ways.",
  reorder: "Every 9th packet is held back, so later ones overtake it.",
  outage: "The line goes dead for about a fifth of a second, then comes back.",
  blackhole: "The line goes dead and stays dead. They should give up.",
  cancel: "One file is called off partway. The other two should be fine.",
};
// Plainer names for what the recordings are called. Anything else is shown as it came.
const NAMES = {
  Baseline: "Nothing wrong",
  "Added delay": "Everything’s slow",
  "Periodic loss": "Some go missing",
  "Reordered delivery": "Out of order",
  "Temporary blackout": "Cut off, then back",
  "Persistent blackout": "Cut off for good",
  "Cancel one stream": "One called off",
};
const WORDS = {
  drop: "lost",
  forwarded: "got through",
  ingress: "set off",
  scheduled: "in the queue",
  client_progress: "file grew",
  handshake_authenticated: "both ends checked",
  faults_armed: "trouble starts",
  client_stream_started: "file started",
  blackout: "line dead",
  periodic_loss: "every 17th",
  client_to_server: "going",
  server_to_client: "coming back",
  server_stream_started: "far end starts it",
  handshake_started: "hello",
  verified_chain_name_ALPN_TLS13: "who they say they are",
  outage: "cut off, then back",
  at_ms: "time",
  sequence: "number",
  ordinal: "in line",
  policy_armed: "trouble on",
  sha256: "fingerprint",
  true: "yes",
  false: "no",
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
const named = (value) => NAMES[value] ?? String(value);
const label = (value) => WORDS[value] ?? String(value).replaceAll("_", " ");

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
      const option = element("option", named(profile.label));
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
      button.append(element("strong", named(run.profile.label)));
      const secondary = element("small");
      secondary.append(
        element(
          "span",
          run.result
            ? `${number(run.result.duration_ms / 1000, 2)} seconds`
            : run.status,
        ),
      );
      secondary.append(
        element("span", run.status === "recorded" ? "" : "just now"),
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
  const content = element("span", value, "fact-value");
  if (unit) content.append(element("small", unit));
  container.append(content, element("span", name, "fact-label"));
  return container;
}

function render() {
  const { run, events } = current;
  const result = run.result;
  $("#title").textContent = named(run.profile.label);
  $("#run-id").textContent = run.id;
  $("#run-type").textContent =
    run.status === "recorded" ? "Recorded earlier." : "Sent just now.";
  const verdict = $("#verdict");
  verdict.className = "verdict";
  if (run.status === "running" || run.status === "cancelling") {
    verdict.textContent = run.status === "running" ? "Going" : "Stopping";
    verdict.classList.add("running");
  } else if (run.status === "cancelled") {
    verdict.textContent = "Stopped";
    verdict.classList.add("failed");
  } else {
    verdict.textContent = result?.passed
      ? "Did what it should"
      : "Something’s off";
    verdict.classList.toggle("failed", !result?.passed);
  }
  const drops = result?.network.drop_reasons || {};
  const injected = (drops.periodic_loss || 0) + (drops.blackout || 0);
  $("#facts").replaceChildren(
    fact(
      "from start to finish",
      result ? number(result.duration_ms / 1000, 2) : "…",
      "s",
    ),
    fact(
      "to say hello and check who’s there",
      result ? number(result.handshake_ms, 1) : "…",
      "ms",
    ),
    fact("packets lost on purpose", result ? number(injected, 0) : "…"),
    fact(
      "packets that got overtaken",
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
  const step = [20, 50, 100, 200, 500].find((s) => maximum / s <= 7) || 1000;
  for (let time = 0; time <= maximum; time += step) {
    const position = x(time);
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
        number(time, 0),
      ),
    );
  }
  for (const [direction, y] of [
    ["Going", 75],
    ["Back", 155],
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
      svg("text", { x: Math.min(x(armed) + 6, 880), y: 15 }, "trouble starts"),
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
        `Packet ${event.packet}, ${label(event.kind)} at ${number(event.at_ms, 1)}`,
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
    const name = element("div", `File ${ids.indexOf(id) + 1}`, "stream-name");
    row.append(name);
    const plot = svg("svg", {
      viewBox: "0 0 600 46",
      preserveAspectRatio: "none",
      class: "stream-plot",
      role: "img",
      "aria-label": `How much of file ${ids.indexOf(id) + 1} had arrived, over time`,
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
        `${number((result?.received_bytes ?? progress.at(-1)?.total_bytes ?? 0) / 1024, 0)} of 256 KB`,
      ),
    );
    status.append(
      element(
        "em",
        result
          ? result.complete
            ? "Every byte right"
            : "Never finished"
          : "On its way",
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
      ? `packet ${event.packet}`
      : event.kind.includes("stream")
        ? `file ${event.stream / 4 + 1}`
        : "—";
    for (const value of [
      number(event.at_ms, 3),
      label(event.kind),
      reference,
      event.reason
        ? label(event.reason)
        : event.bytes
          ? `${event.bytes} bytes`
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
    `Show more, ${Math.min(limit, events.length)} of ${events.length} so far`;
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
          ? number(value, 3)
          : key === "sha256"
            ? value
            : (WORDS[value] ?? String(value)),
      ),
    );
  }
  if (event.packet) {
    const related = current.events.filter(
      (item) => item.packet === event.packet,
    );
    list.append(
      element("dt", "its whole story"),
      element("dd", related.map((item) => label(item.kind)).join(", then ")),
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
    row.append(
      element(
        "strong",
        trace.endpoint === "client" ? "This end" : "The far end",
      ),
    );
    row.append(element("span", `${number(trace.events, 0)} things noted`));
    row.append(
      element(
        "span",
        `${number(trace.event_counts["recovery:packet_lost"] || 0, 0)} given up as lost`,
      ),
    );
    row.append(
      element(
        "span",
        `${number(trace.event_counts["recovery:spurious_loss"] || 0, 0)} only late`,
      ),
    );
    const link = element("a", "Save its diary");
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
  feedback("Setting up both ends");
  try {
    const response = await request("/api/runs", {
      profile: $("#profile").value,
    });
    await refresh();
    await selectRun(response.id);
    feedback("On their way");
  } catch (error) {
    feedback(label(error.message));
    await refresh();
  }
});
$("#cancel").addEventListener("click", async () => {
  if (!state.active) return;
  try {
    await request(`/api/runs/${state.active}/cancel`, {});
    feedback("Stopping");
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
    if (wasActive && !state.active) feedback("Done, and saved");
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
