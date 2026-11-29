// Dashboard: the state of the server at a glance. What needs attention comes first; every number
// says where it comes from. Each part loads on its own: a part that cannot be read says so, and the
// rest of the page stays.
(function () {
  "use strict";
  var LP = window.LP;
  var h = LP.h;
  var t = LP.t;

  // Shared badges and bars, used by several screens.
  LP.domainStatus = function (stats) {
    if (!stats) { return LP.badge(t("no client"), ""); }
    if (stats.status === "active") { return LP.badge(t("active"), "ok"); }
    if (stats.status === "idle") { return LP.badge(t("idle"), "warn"); }
    if (stats.status === "unresponsive") { return LP.badge(t("unresponsive"), "danger"); }
    return LP.badge(stats.status || t("unknown"), "");
  };

  LP.httpBadge = function (code) {
    var kind = code >= 500 ? "danger" : code >= 400 ? "warn" : code >= 300 ? "accent" : "ok";
    return LP.badge(String(code), kind);
  };

  // bars draws one horizontal bar per row, scaled to the largest value. The width is
  // set as a DOM property, which the page policy allows; style attributes are not used.
  LP.bars = function (items) {
    var max = items.reduce(function (m, it) { return Math.max(m, it.value); }, 0) || 1;
    var wrap = h("div", { class: "grid gap-2.5" });
    items.forEach(function (it) {
      var fill = h("i");
      fill.style.width = Math.max(2, Math.round((it.value / max) * 100)) + "%";
      wrap.appendChild(h("div", { class: "grid grid-cols-[minmax(0,1fr)_minmax(60px,2fr)_auto] items-center gap-2.5 text-[12.5px]" }, [
        h("span", { class: "truncate", text: it.label, title: it.label }),
        h("div", { class: "bar", role: "img", "aria-label": it.label + ": " + LP.fmt.bytes(it.value) }, [fill]),
        h("span", { class: "text-right tabular-nums text-ink-2", text: LP.fmt.bytes(it.value) })
      ]));
    });
    return wrap;
  };

  // usage is the share of a monthly quota used, 0 to 1, or null when the domain has no quota.
  function usage(quota) {
    if (!quota || !(quota.quotaBytes > 0)) { return null; }
    return quota.usedBytes / quota.quotaBytes;
  }

  // meter draws a quota meter. The colour follows the share used.
  LP.meter = function (share) {
    var level = share >= 1 ? "meter-danger" : share >= 0.8 ? "meter-warn" : "";
    var fill = h("i");
    fill.style.width = Math.min(100, Math.max(0, Math.round(share * 100))) + "%";
    return h("div", { class: "meter " + level, role: "img", "aria-label": t("{percent} of the monthly quota used", { percent: Math.round(share * 100) + " %" }) }, [fill]);
  };

  function metric(label, value, sub) {
    return h("div", { class: "card" }, [
      h("div", { class: "metric-label", text: label }),
      h("div", { class: "metric-value", text: value }),
      h("div", { class: "metric-sub", text: sub })
    ]);
  }

  // loadDashboard reads every part. Only the domain list is required; the rest may fail alone.
  function loadDashboard() {
    var started = Date.now();
    return Promise.all([
      LP.api("GET", "/domains"),
      LP.api("GET", "/stats"),
      LP.api("GET", "/health"),
      LP.api("GET", "/requests?limit=8")
    ]).then(function (all) {
      var domains = all[0], stats = all[1], health = all[2], requests = all[3];
      if (!domains.ok) { throw new Error("dashboard"); }
      var latency = Date.now() - started;
      var today = LP.day(0);
      var names = domains.data.map(function (d) { return d.name; });
      // Today's traffic and each domain's monthly quota: one request per domain, each may fail alone.
      return Promise.all([
        Promise.all(names.map(function (name) {
          return LP.api("GET", "/domains/" + encodeURIComponent(name) + "/traffic?from=" + today + "&to=" + today);
        })),
        Promise.all(names.map(function (name) {
          return LP.api("GET", "/domains/" + encodeURIComponent(name) + "/quota");
        }))
      ]).then(function (both) {
        var perDomain = {}, quotas = {};
        names.forEach(function (name, i) {
          var tr = both[0][i], q = both[1][i];
          perDomain[name] = tr.ok ? (tr.data.consumptions || []).reduce(function (s, c) { return s + (c.BytesUsed || 0); }, 0) : null;
          quotas[name] = q.ok ? q.data : null;
        });
        return {
          domains: domains.data,
          stats: stats.ok ? stats.data : null,
          health: health.ok ? health.data : null,
          healthOk: health.ok,
          latency: latency,
          requests: requests.ok ? requests.data : null,
          perDomain: perDomain,
          quotas: quotas
        };
      });
    });
  }

  // attentionItems lists what needs the operator's attention, most urgent first.
  function attentionItems(d) {
    var items = [];
    var statsByName = {};
    (d.stats || []).forEach(function (s) { statsByName[s.domain] = s; });
    d.domains.forEach(function (dom) {
      var share = usage(d.quotas[dom.name]);
      if (share !== null && share >= 1) {
        items.push({ kind: "danger", text: t("{name} has used its monthly quota.", { name: dom.name }), href: "#/traffic" });
      } else if (share !== null && share >= 0.8) {
        items.push({ kind: "warn", text: t("{name} has used {percent} of its monthly quota.", { name: dom.name, percent: Math.round(share * 100) + " %" }), href: "#/traffic" });
      }
      var st = statsByName[dom.name];
      if (st && st.status === "unresponsive") {
        items.push({ kind: "danger", text: t("{name}: the client does not answer.", { name: dom.name }), href: "#/domains/" + encodeURIComponent(dom.name) });
      }
      if (st && st.pendingVisitors > 0 && st.clients === 0) {
        items.push({ kind: "warn", text: t("{name}: {count} visitors are waiting and no client is connected.", { name: dom.name, count: st.pendingVisitors }), href: "#/domains/" + encodeURIComponent(dom.name) });
      }
    });
    Object.keys(d.health ? d.health.checks || {} : {}).forEach(function (name) {
      if (d.health.checks[name] !== "ok") {
        items.push({ kind: "danger", text: t("{name} is down.", { name: name }), href: "#/dashboard" });
      }
    });
    if (!d.healthOk) {
      items.push({ kind: "danger", text: t("The health check failed."), href: "#/dashboard" });
    }
    return items;
  }

  function attentionBlock(d, redraw) {
    var card = h("div", { class: "card mb-5", "aria-labelledby": "attention-title" }, [
      h("div", { class: "card-head" }, [h("h2", { id: "attention-title", text: t("Needs attention") })])
    ]);
    if (d.stats === null) {
      card.appendChild(LP.state(t("Domain status could not be read."), t("The rest of the page is current."), LP.retryButton(redraw)));
      return card;
    }
    var items = attentionItems(d);
    if (items.length === 0) {
      card.appendChild(h("div", { class: "attention-ok", role: "status" }, [h("span", { "aria-hidden": "true", text: "✓" }), t("Nothing needs attention right now.")]));
      return card;
    }
    card.appendChild(h("div", { class: "attention" }, items.map(function (it) {
      return h("div", { class: "attention-item attention-item-" + it.kind }, [
        h("span", { text: it.text }),
        h("a", { href: it.href, class: "shrink-0 font-medium", text: t("Open") })
      ]);
    })));
    return card;
  }

  function componentsBlock(d, redraw) {
    var card = h("div", { class: "card" }, [h("div", { class: "card-head" }, [h("h2", { text: t("Component status") })])]);
    if (!d.health) {
      card.appendChild(LP.state(t("Component status could not be read."), null, LP.retryButton(redraw)));
      return card;
    }
    var checks = d.health.checks || {};
    var names = Object.keys(checks).sort();
    if (names.length === 0) {
      card.appendChild(h("p", { class: "muted", text: t("No component reports its state.") }));
      return card;
    }
    card.appendChild(h("div", { class: "flex flex-wrap gap-2" }, names.map(function (name) {
      var up = checks[name] === "ok";
      return h("div", { class: "flex items-center gap-2 rounded-lg border border-line px-3 py-2" }, [
        h("span", { class: "font-mono text-[13px]", text: name }),
        LP.badge(up ? t("ok") : t("down"), up ? "ok" : "danger")
      ]);
    })));
    return card;
  }

  function domainsBlock(d, redraw) {
    var card = h("div", { class: "card" }, [h("div", { class: "card-head" }, [h("h2", { text: t("Domain status") })])]);
    if (d.domains.length === 0) {
      card.appendChild(LP.state(t("No domains yet."), t("Create one from the Domains section."), h("a", { class: "btn", href: "#/domains", text: t("Go to Domains") })));
      return card;
    }
    var statsByName = {};
    (d.stats || []).forEach(function (s) { statsByName[s.domain] = s; });
    if (d.stats === null) {
      card.appendChild(h("p", { class: "muted mb-3 text-[13px]", text: t("The connection state of each domain could not be read.") }));
      card.appendChild(LP.retryButton(redraw));
    }
    card.appendChild(h("div", { class: "grid gap-2" }, d.domains.slice(0, 10).map(function (dom) {
      var share = usage(d.quotas[dom.name]);
      return h("a", { class: "grid gap-1.5 rounded-lg px-2 py-2 hover:bg-surface-2 hover:no-underline", href: "#/domains/" + encodeURIComponent(dom.name) }, [
        h("div", { class: "flex items-center justify-between gap-3" }, [
          h("span", { class: "truncate font-medium text-ink", text: dom.name }),
          dom.disabled ? LP.badge(t("disabled"), "danger") : LP.domainStatus(statsByName[dom.name])
        ]),
        share === null ? null : h("div", { class: "flex items-center gap-2 text-[12px] text-ink-2" }, [
          h("span", { class: "tabular-nums", text: Math.round(share * 100) + " %" }),
          h("div", { class: "min-w-0 flex-1" }, [LP.meter(share)]),
          h("span", { text: t("of the monthly quota") })
        ])
      ]);
    })));
    return card;
  }

  function draw(root) {
    var redraw = function () { LP.refresh(root, loadDashboard, build); };
    function build(d) {
      var clients = 0, sessions = 0, pending = 0, total = 0;
      (d.stats || []).forEach(function (s) {
        clients += s.clients; sessions += s.activeSessions; pending += s.pendingVisitors; total += s.bytesSinceStart;
      });
      var todayTotal = Object.keys(d.perDomain).reduce(function (s, k) { return s + (d.perDomain[k] || 0); }, 0);
      var online = (d.stats || []).filter(function (s) { return s.status === "active"; }).length;
      var fragment = document.createDocumentFragment();

      fragment.appendChild(h("div", { class: "page-head" }, [
        h("div", null, [
          h("h1", { text: t("Dashboard") }),
          h("p", { text: t("The state of Lipstick right now.") })
        ]),
        h("div", { class: "flex items-center gap-2" }, [
          d.healthOk
            ? LP.badge(t("Server healthy · {ms} ms", { ms: d.latency }), "ok")
            : LP.badge(t("Server has problems"), "danger"),
          h("button", { class: "btn btn-sm", type: "button", text: t("Refresh"), on: { click: redraw } })
        ])
      ]));

      fragment.appendChild(attentionBlock(d, redraw));

      fragment.appendChild(h("div", { class: "grid-metrics grid-metrics-3" }, [
        metric(t("Published domains"), LP.fmt.num(d.domains.length), d.stats === null ? t("status unavailable") : t("{count} with an active client", { count: online })),
        metric(t("Connected clients"), d.stats === null ? "—" : LP.fmt.num(clients), t("live")),
        metric(t("Active sessions"), d.stats === null ? "—" : LP.fmt.num(sessions), t("open tunnel connections")),
        metric(t("Waiting visitors"), d.stats === null ? "—" : LP.fmt.num(pending), t("waiting for a client")),
        metric(t("Traffic today"), LP.fmt.bytes(todayTotal), t("from the daily record")),
        metric(t("Traffic since start"), d.stats === null ? "—" : LP.fmt.bytes(total), t("sum of the cluster's servers"))
      ]));

      var perDomainBars = d.domains.map(function (dom) {
        return { label: dom.name, value: d.perDomain[dom.name] || 0 };
      }).sort(function (a, b) { return b.value - a.value; }).slice(0, 8);

      fragment.appendChild(h("div", { class: "grid-2 mb-5" }, [
        h("div", { class: "card" }, [
          h("div", { class: "card-head" }, [h("h2", { text: t("Traffic today by domain") })]),
          perDomainBars.length
            ? LP.bars(perDomainBars)
            : h("p", { class: "muted", text: t("No domain has transferred data today.") })
        ]),
        domainsBlock(d, redraw)
      ]));

      fragment.appendChild(h("div", { class: "grid-2 mb-5" }, [
        componentsBlock(d, redraw),
        h("div", { class: "card" }, [
          h("div", { class: "card-head" }, [h("h2", { text: t("Recent activity") })]),
          d.requests === null
            ? LP.state(t("Recent requests could not be read."), null, LP.retryButton(redraw))
            : LP.table({
                pageSize: 8,
                emptyText: t("No requests recorded yet."),
                columns: [
                  { label: t("Time"), render: function (r) { return LP.fmt.time(r.time); } },
                  { label: t("Domain"), key: "domain" },
                  { label: t("Status"), render: function (r) { return LP.httpBadge(r.status); } },
                  { label: t("Duration"), num: true, render: function (r) { return LP.fmt.duration(r.durationMs); } }
                ],
                rows: d.requests
              })
        ])
      ]));
      return fragment;
    }
    LP.load(root, loadDashboard, function (d) {
      root.appendChild(build(d));
    });
  }

  LP.screens.dashboard = { title: "Dashboard", render: draw };
})();
