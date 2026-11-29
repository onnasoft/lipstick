// Traffic and requests: the request history with filters, and what it says about health.
(function () {
  "use strict";
  var LP = window.LP;
  var h = LP.h;
  var t = LP.t;

  var METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];

  function select(options, name, label) {
    var s = h("select", { class: "input", name: name, "aria-label": label });
    options.forEach(function (o) { s.appendChild(h("option", { value: o[0], text: o[1] })); });
    return s;
  }

  // percentile of a sorted array of numbers.
  function percentile(sorted, p) {
    if (sorted.length === 0) { return 0; }
    var idx = Math.min(sorted.length - 1, Math.ceil((p / 100) * sorted.length) - 1);
    return sorted[Math.max(0, idx)];
  }

  function summary(rows) {
    var durations = rows.map(function (r) { return r.durationMs; }).sort(function (a, b) { return a - b; });
    var errors = rows.filter(function (r) { return r.status >= 400; }).length;
    var bytes = rows.reduce(function (s, r) { return s + (r.responseBytes || 0); }, 0);
    var avg = durations.length ? Math.round(durations.reduce(function (s, d) { return s + d; }, 0) / durations.length) : 0;
    return [
      LP.metricCard(t("Requests"), LP.fmt.num(rows.length), t("with these filters")),
      LP.metricCard(t("Errors"), rows.length ? Math.round((errors / rows.length) * 100) + " %" : "—", t("{count} with status 4xx or 5xx", { count: errors })),
      LP.metricCard(t("Duration"), LP.fmt.duration(avg), t("average · p95 {p95}", { p95: LP.fmt.duration(percentile(durations, 95)) })),
      LP.metricCard(t("Responses"), LP.fmt.bytes(bytes), t("total size returned"))
    ];
  }

  // trafficByDomain reads each domain with its monthly usage and quota. A domain whose usage cannot
  // be read is listed with no figure, rather than as zero.
  function trafficByDomain() {
    return LP.api("GET", "/domains").then(function (res) {
      if (!res.ok) { throw new Error("domains"); }
      return Promise.all(res.data.map(function (dom) {
        return LP.api("GET", "/domains/" + encodeURIComponent(dom.name) + "/quota").then(function (q) {
          return { dom: dom, quota: q.ok ? q.data : null };
        });
      }));
    });
  }

  // trafficManagement shows, for every domain, how much of its monthly quota it has used, the
  // bandwidth it is allowed, and whether it is off. The limits are changed in the domain's settings.
  function trafficManagement() {
    var box = h("div", { class: "section mb-6" });
    var redraw = function () { LP.refresh(box, trafficByDomain, build); };
    function build(rows) {
      var fragment = document.createDocumentFragment();
      var measured = rows.filter(function (r) { return r.quota && r.quota.quotaBytes > 0; });
      var nearing = measured.filter(function (r) { return r.quota.usedBytes / r.quota.quotaBytes >= 0.8; }).length;
      var used = rows.reduce(function (s, r) { return s + (r.quota ? r.quota.usedBytes : 0); }, 0);
      fragment.appendChild(h("div", { class: "section-head" }, [
        h("h2", { text: t("Traffic by domain") }),
        h("button", { class: "btn btn-sm", type: "button", text: t("Refresh"), on: { click: redraw } })
      ]));
      fragment.appendChild(h("p", { class: "muted mb-3 text-[13px]", text: t("Monthly use against each domain's quota. Change a quota or a bandwidth limit in the domain's settings.") }));
      fragment.appendChild(h("div", { class: "grid-metrics grid-metrics-3" }, [
        LP.metricCard(t("Used this month"), LP.fmt.bytes(used), t("all domains")),
        LP.metricCard(t("Near or over quota"), LP.fmt.num(nearing), t("80 % or more of their quota")),
        LP.metricCard(t("Without quota"), LP.fmt.num(rows.length - measured.length), t("use the server default"))
      ]));
      if (rows.length === 0) {
        fragment.appendChild(LP.state(t("No domains yet."), t("Create one from the Domains section."), h("a", { class: "btn", href: "#/domains", text: t("Go to Domains") })));
        return fragment;
      }
      var tableRows = rows.slice().sort(function (a, b) {
        var sa = a.quota && a.quota.quotaBytes > 0 ? a.quota.usedBytes / a.quota.quotaBytes : -1;
        var sb = b.quota && b.quota.quotaBytes > 0 ? b.quota.usedBytes / b.quota.quotaBytes : -1;
        return sb - sa;
      });
      fragment.appendChild(LP.table({
        text: function (r) { return r.dom.name; },
        searchPlaceholder: t("Search domain…"),
        emptyText: t("No domain matches."),
        rows: tableRows,
        columns: [
          { label: t("Domain"), render: function (r) { return h("a", { href: "#/domains/" + encodeURIComponent(r.dom.name), text: r.dom.name }); } },
          { label: t("Used this month"), num: true, render: function (r) { return r.quota ? LP.fmt.bytes(r.quota.usedBytes) : h("span", { class: "muted", text: t("unavailable") }); } },
          { label: t("Quota"), render: function (r) {
              if (!r.quota) { return "—"; }
              return r.quota.quotaBytes > 0 ? LP.fmt.bytes(r.quota.quotaBytes) : t("no quota");
            } },
          { label: t("Usage"), render: function (r) {
              if (!r.quota || !(r.quota.quotaBytes > 0)) { return h("span", { class: "muted", text: "—" }); }
              var share = r.quota.usedBytes / r.quota.quotaBytes;
              return h("div", { class: "flex items-center gap-2 min-w-[140px]" }, [
                h("span", { class: "min-w-0 flex-1" }, [LP.meter(share)]),
                h("span", { class: "tabular-nums text-[12px] text-ink-2", text: Math.round(share * 100) + " %" })
              ]);
            } },
          { label: t("Bandwidth"), render: function (r) {
              return r.dom.bandwidthBytesPerSecond > 0 ? LP.fmt.bytes(r.dom.bandwidthBytesPerSecond) + "/s" : t("server default");
            } },
          { label: t("Status"), render: function (r) {
              return r.dom.disabled ? LP.badge(t("disabled"), "danger") : LP.badge(t("enabled"), "ok");
            } },
          { label: "", render: function (r) {
              return h("a", { class: "text-[13px]", href: "#/domains/" + encodeURIComponent(r.dom.name), text: t("Settings") });
            } }
        ]
      }));
      return fragment;
    }
    LP.load(box, trafficByDomain, function (rows) { box.appendChild(build(rows)); });
    return box;
  }

  function render(root) {
    LP.clear(root);
    root.appendChild(h("div", { class: "page-head" }, [
      h("div", null, [h("h1", { text: t("Traffic and requests") }), h("p", { text: t("Traffic by domain, and the finished HTTP requests. No headers or bodies.") })])
    ]));
    root.appendChild(trafficManagement());

    LP.api("GET", "/domains").then(function (res) {
      var domains = res.ok ? res.data : [];
      var domainSelect = select([["", t("All domains")]].concat(domains.map(function (d) { return [d.name, d.name]; })), "domain", t("Domain"));
      var port = h("input", { class: "input", name: "port", type: "number", min: "1", max: "65535", placeholder: t("Port"), "aria-label": t("Port") });
      var method = select([["", t("All methods")]].concat(METHODS.map(function (m) { return [m, m]; })), "method", t("Method"));
      var klass = select([
        ["", t("All statuses")], ["2", t("2xx successful")], ["3", t("3xx redirects")],
        ["4", t("4xx client errors")], ["5", t("5xx server errors")]
      ], "class", t("HTTP status"));
      var limit = select([["100", t("Last 100")], ["300", t("Last 300")], ["500", t("Last 500")]], "limit", t("Amount"));
      var from = h("input", { class: "input", type: "date", name: "from", "aria-label": t("From") });
      var to = h("input", { class: "input", type: "date", name: "to", "aria-label": t("To") });
      var apply = h("button", { class: "btn btn-primary", type: "submit", text: t("Apply") });
      var filters = h("form", { class: "card mb-4 grid gap-3 grid-cols-[repeat(auto-fit,minmax(170px,1fr))] items-end" }, [
        LP.field(t("Domain"), domainSelect).node,
        LP.field(t("Port"), port, t("5050 is the proxy")).node,
        LP.field(t("Method"), method).node,
        LP.field(t("Status"), klass).node,
        LP.field(t("Amount"), limit).node,
        LP.field(t("From"), from, t("7-day record")).node,
        LP.field(t("To"), to).node,
        h("div", { class: "flex gap-2" }, [apply])
      ]);
      var results = h("div");
      root.appendChild(filters);
      root.appendChild(results);

      function load() {
        LP.clear(results);
        results.appendChild(LP.loading());
        var params = [];
        if (domainSelect.value) { params.push("domain=" + encodeURIComponent(domainSelect.value)); }
        if (port.value) { params.push("port=" + encodeURIComponent(port.value)); }
        if (limit.value) { params.push("limit=" + encodeURIComponent(limit.value)); }
        if (from.value) { params.push("from=" + encodeURIComponent(from.value)); }
        if (to.value) { params.push("to=" + encodeURIComponent(to.value)); }
        var url = "/requests" + (params.length ? "?" + params.join("&") : "");
        LP.api("GET", url).then(function (r) {
          LP.clear(results);
          if (!r.ok) {
            results.appendChild(LP.state(t("The log could not be loaded."), LP.errorText(r, ""), LP.retryButton(load)));
            return;
          }
          // Method and status class are filtered here: the server does not offer them yet.
          var rows = r.data.filter(function (row) {
            if (method.value && row.method !== method.value) { return false; }
            if (klass.value && String(row.status).charAt(0) !== klass.value) { return false; }
            return true;
          });
          results.appendChild(h("div", { class: "grid-metrics" }, summary(rows)));
          results.appendChild(LP.table({
            text: function (row) { return row.path + " " + row.domain + " " + row.method; },
            searchPlaceholder: t("Search path or domain…"),
            emptyText: t("No request matches these filters."),
            rows: rows,
            columns: [
              { label: t("Time"), render: function (row) { return LP.fmt.date(row.time); } },
              { label: t("Domain"), render: function (row) { return h("a", { href: "#/domains/" + encodeURIComponent(row.domain), text: row.domain }); } },
              { label: t("Port"), num: true, key: "port" },
              { label: t("Method"), render: function (row) { return h("span", { class: "badge badge-plain", text: row.method }); } },
              { label: t("Path"), render: function (row) { return h("code", { class: "block max-w-[320px] truncate", title: row.path, text: row.path }); } },
              { label: t("Status"), render: function (row) { return LP.httpBadge(row.status); } },
              { label: t("Duration"), num: true, render: function (row) { return LP.fmt.duration(row.durationMs); } },
              { label: t("Response"), num: true, render: function (row) { return LP.fmt.bytes(row.responseBytes); } }
            ]
          }));
        });
      }

      filters.addEventListener("submit", function (event) { event.preventDefault(); load(); });
      load();
    });
  }

  LP.screens.traffic = { title: "Traffic and requests", render: render };
})();
