const $ = (s) => document.querySelector(s);
let currentJob = null;
let timer = null;
let credentials = [];
let settings = {};

async function api(path, body) {
  const opts = { credentials: "same-origin" };
  if (body) {
    opts.method = "POST";
    opts.headers = { "Content-Type": "application/json" };
    opts.body = JSON.stringify(body);
  }
  const r = await fetch(path, opts);
  if (r.status === 401) {
    throw new Error("Your session expired. Reload this page from the plugin menu.");
  }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) {
    throw new Error(data.error || "HTTP " + r.status);
  }
  return data;
}

function esc(s) {
  return String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
}

let viewing = null;
let stateTimer = null;

function setBusy(busy) {
  document.querySelectorAll("button[data-apply],#connect").forEach((b) => (b.disabled = busy));
  $("#cancel").hidden = !busy;
}

function ago(from, now) {
  const s = Math.max(0, Math.round((new Date(now) - new Date(from)) / 1000));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.floor(s / 60) + "m " + (s % 60) + "s";
  return Math.floor(s / 3600) + "h " + Math.floor((s % 3600) / 60) + "m";
}

function clock(t) {
  return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

function jobName(job) {
  const label = document.querySelector('button[data-step="' + job.step + '"]');
  if (job.step === "auto") return "Automatic update";
  if (label && label.dataset.title) return label.dataset.title;
  return job.apply ? "Apply" : "Plan";
}

function pct(job) {
  return job.total > 0 ? Math.min(100, Math.round((job.done / job.total) * 100)) : null;
}

function renderStatus(latest) {
  const bar = $("#status");
  if (!bar) return;
  if (!latest) {
    bar.className = "statusbar";
    bar.innerHTML = '<span class="dot"></span><span>Idle: nothing has run since the plugin started.</span>';
    return;
  }
  bar.className = "statusbar " + latest.status;
  let text;
  if (latest.status === "running") {
    const p = pct(latest);
    text = "Running: " + esc(jobName(latest)) + " - " + esc(latest.phase || "working") + (latest.total > 0 ? " " + latest.done + "/" + latest.total + " (" + p + "%)" : "") + " - " + ago(latest.started, latest.now);
  } else {
    const verb = { done: "Finished", failed: "Failed", cancelled: "Cancelled" }[latest.status] || latest.status;
    text = verb + ": " + esc(jobName(latest)) + (latest.apply ? "" : " (plan)") + " at " + clock(latest.finished) + ", took " + ago(latest.started, latest.finished) + (latest.error ? " - " + esc(latest.error) : "");
  }
  bar.innerHTML = '<span class="dot"></span><span>' + text + "</span>";
}

function render(job) {
  $("#output-card").hidden = false;
  $("#job-title").textContent = jobName(job) + (job.step === "auto" ? " (" + job.origin + ")" : job.apply ? " (applied)" : " (plan)");
  const pill = $("#job-status");
  pill.textContent = job.status;
  pill.className = "pill " + job.status;
  const prog = $("#progress");
  if (prog) {
    const running = job.status === "running";
    prog.hidden = !running;
    if (running) {
      const p = pct(job);
      $("#phase").textContent = (job.phase || "Working") + (job.total > 0 ? "  " + job.done + " of " + job.total : "");
      const b = $("#bar");
      b.className = p === null ? "bar indeterminate" : "bar";
      $("#bar-fill").style.width = p === null ? "" : p + "%";
      const quiet = Math.round((new Date(job.now) - new Date(job.last_progress)) / 1000);
      const t = $("#timing");
      t.textContent = "Running for " + ago(job.started, job.now) + ". Last progress " + ago(job.last_progress, job.now) + " ago." + (quiet > 120 ? " It has been quiet a while: it may be waiting on Silo or Plex." : "");
      t.className = quiet > 120 ? "stalled" : "muted";
    }
  }
  const log = $("#log");
  const stick = log.scrollTop + log.clientHeight >= log.scrollHeight - 30;
  log.textContent = (job.log || "") + (job.error ? "\nERROR: " + job.error : "");
  if (stick) log.scrollTop = log.scrollHeight;
  credentials = job.credentials || [];
  const creds = $("#creds");
  if (!creds) return;
  creds.hidden = credentials.length === 0;
  $("#creds-table").innerHTML =
    "<tr><th>User</th><th>Email</th><th>Temporary password</th></tr>" +
    credentials.map((c) => "<tr><td>" + esc(c.user) + "</td><td>" + esc(c.email) + "</td><td><code>" + esc(c.password) + "</code></td></tr>").join("");
}

function renderRecent(list) {
  const box = $("#recent");
  if (!box) return;
  if (!list || list.length === 0) {
    box.innerHTML = '<p class="muted" style="padding:10px">No runs yet.</p>';
    return;
  }
  box.innerHTML =
    "<table><tr><th>Started</th><th>What</th><th>Why</th><th>Took</th><th>Result</th></tr>" +
    list.map((j) => {
      const took = j.finished ? ago(j.started, j.finished) : ago(j.started, j.now) + "...";
      const what = jobName(j) + (j.apply || j.step === "auto" ? "" : " (plan)");
      const why = j.step === "auto" ? j.origin : "you";
      const result = j.status === "running" ? (j.phase || "running") + (j.total > 0 ? " " + pct(j) + "%" : "") : j.status + (j.error ? ": " + j.error : "");
      return '<tr data-id="' + esc(j.id) + '"><td>' + clock(j.started) + "</td><td>" + esc(what) + "</td><td>" + esc(why) + "</td><td>" + took + '</td><td class="st-' + j.status + '">' + esc(result) + "</td></tr>";
    }).join("") + "</table>";
  box.querySelectorAll("tr[data-id]").forEach((tr) =>
    tr.addEventListener("click", async () => {
      viewing = tr.dataset.id;
      try {
        render(await api("api/job?id=" + encodeURIComponent(viewing)));
        $("#output-card").scrollIntoView({ behavior: "smooth" });
      } catch (e) {
        alert(e.message);
      }
    })
  );
}

const statusHooks = [];

async function refresh() {
  clearTimeout(stateTimer);
  let running = false;
  try {
    const s = await api("api/state");
    const latest = s.latest;
    running = !!latest && latest.status === "running";
    renderStatus(latest);
    renderRecent(s.recent);
    statusHooks.forEach((h) => h(s));
    if (latest && (running || !viewing || viewing === latest.id || currentJob === latest.id)) {
      viewing = latest.id;
      render(latest);
    }
    setBusy(running);
    if (!running) currentJob = null;
  } catch (e) {
    const bar = $("#status");
    if (bar) bar.textContent = e.message;
  }
  stateTimer = setTimeout(refresh, running ? 2000 : 10000);
}

async function start(body) {
  try {
    const r = await api("api/start", body);
    currentJob = r.id;
    viewing = r.id;
    setBusy(true);
    refresh();
  } catch (e) {
    alert(e.message);
  }
}

function fillConn(v) {
  settings = v;
  $("#silo_url").value = v.silo_url || v.suggested_silo_url || "";
  if (!v.silo_url && v.suggested_silo_url) $("#connect-status").textContent = "Silo address found automatically; add the keys and save.";
  $("#plex_url").value = v.plex_url || "";
  $("#silo_admin_key").placeholder = v.has_silo_admin_key ? "saved (leave blank to keep)" : "";
  $("#plex_token").placeholder = v.has_plex_token ? "saved (leave blank to keep)" : "";
  $("#silo_admin_key").value = "";
  $("#plex_token").value = "";
}

function collectConn() {
  return {
    silo_url: $("#silo_url").value,
    silo_admin_key: $("#silo_admin_key").value,
    plex_url: $("#plex_url").value,
    plex_token: $("#plex_token").value,
  };
}

const page = { fill: fillConn, collect: collectConn, connected: () => {} };

async function save() {
  const v = await api("api/settings", page.collect());
  page.fill(v);
  return v;
}

function boot() {
  $("#connect").addEventListener("click", async () => {
    $("#connect-status").textContent = "Saving...";
    try {
      const v = await save();
      if (v.missing && v.missing.length) {
        $("#connect-status").textContent = "Still needed: " + v.missing.join(", ");
        return;
      }
      if (v.problems && v.problems.length) {
        $("#connect-status").textContent = "Saved, but: " + v.problems.join("; ");
        return;
      }
      $("#connect-status").textContent = "Saved and checked: Silo and Plex both accept the details";
      page.connected();
    } catch (e) {
      $("#connect-status").textContent = e.message;
    }
  });

  document.querySelectorAll("button[data-apply]").forEach((b) => {
    b.addEventListener("click", async () => {
      const apply = b.dataset.apply === "1";
      try {
        const v = await save();
        if (v.missing && v.missing.length) {
          alert("Fill in the connection details first: " + v.missing.join(", "));
          return;
        }
        if (v.problems && v.problems.length) {
          $("#connect-status").textContent = v.problems.join("; ");
          alert("Fix the connection first: " + v.problems.join("; "));
          return;
        }
      } catch (e) {
        alert(e.message);
        return;
      }
      if (apply && !confirm("This writes to Silo. Continue?")) return;
      start({ step: b.dataset.step || "", apply });
    });
  });

  $("#cancel").addEventListener("click", () => viewing && api("api/cancel", { id: viewing }).then(refresh).catch((e) => alert(e.message)));

  const dl = $("#download");
  if (dl) {
    dl.addEventListener("click", () => {
      const rows = [["username", "email", "temporary_password"]].concat(credentials.map((c) => [c.user, c.email, c.password]));
      const csv = rows.map((r) => r.map((v) => '"' + String(v).replace(/"/g, '""') + '"').join(",")).join("\n");
      const a = document.createElement("a");
      a.href = URL.createObjectURL(new Blob([csv], { type: "text/csv" }));
      a.download = "silo-temporary-passwords.csv";
      a.click();
    });
  }

  (async () => {
    try {
      const v = await api("api/settings?origin=" + encodeURIComponent(location.origin));
      page.fill(v);
      if (!v.missing || v.missing.length === 0) page.connected();
    } catch (e) {
      $("#connect-status").textContent = e.message;
    }
    refresh();
  })();
}
