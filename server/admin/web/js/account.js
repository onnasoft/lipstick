// My account: who is signed in, and changing the password. The server ends every
// session of the account after a change, so the page returns to the login form.
(function () {
  "use strict";
  var LP = window.LP;
  var h = LP.h;
  var t = LP.t;

  function render(root) {
    LP.clear(root);
    var me = LP.me || {};
    root.appendChild(h("div", { class: "page-head" }, [
      h("div", null, [h("h1", { text: t("My account") }), h("p", { text: t("Your details and your password. Only you can change it.") })])
    ]));

    var current = h("input", { class: "input", type: "password", autocomplete: "current-password", required: true });
    var next = h("input", { class: "input", type: "password", autocomplete: "new-password", minlength: "12", required: true });
    var confirmInput = h("input", { class: "input", type: "password", autocomplete: "new-password", required: true });
    var fCurrent = LP.field(t("Current password"), current);
    var fNext = LP.field(t("New password"), next, t("12 characters or more."));
    var fConfirm = LP.field(t("Repeat the new password"), confirmInput);
    var status = h("div", { class: "msg", role: "status" });
    var submit = h("button", { class: "btn btn-primary", type: "submit", text: t("Change password") });

    var form = h("form", { class: "form max-w-md" }, [
      fCurrent.node, fNext.node, fConfirm.node,
      h("div", { class: "flex items-center justify-between gap-3" }, [status, submit])
    ]);

    form.addEventListener("submit", function (event) {
      event.preventDefault();
      var ok = true;
      fCurrent.setError(current.value ? "" : t("Enter your current password."));
      if (!current.value) { ok = false; }
      fNext.setError(next.value.length >= 12 ? "" : t("It must be at least 12 characters."));
      if (next.value.length < 12) { ok = false; }
      fConfirm.setError(confirmInput.value === next.value ? "" : t("The passwords do not match."));
      if (confirmInput.value !== next.value) { ok = false; }
      if (next.value && next.value === current.value) {
        fNext.setError(t("Choose a password different from the current one."));
        ok = false;
      }
      if (!ok) { status.textContent = ""; return; }

      submit.disabled = true;
      status.textContent = t("Changing…");
      status.className = "msg";
      LP.api("POST", "/account/password", { currentPassword: current.value, newPassword: next.value }).then(function (res) {
        current.value = next.value = confirmInput.value = "";
        submit.disabled = false;
        if (!res.ok) {
          status.textContent = LP.errorText(res, t("The password could not be changed."));
          status.className = "msg msg-error";
          return;
        }
        status.textContent = t("Password changed. Sign in again with the new one.");
        status.className = "msg msg-ok";
        setTimeout(function () { window.location.reload(); }, 1500);
      });
    });

    root.appendChild(h("div", { class: "grid-2" }, [
      h("div", { class: "card" }, [
        h("div", { class: "card-head" }, [h("h2", { text: t("Password") })]),
        form
      ]),
      h("div", { class: "card" }, [
        h("div", { class: "card-head" }, [h("h2", { text: t("Session") })]),
        h("dl", { class: "kv" }, [
          h("dt", { text: t("User") }), h("dd", { text: me.username || "—" }),
          h("dt", { text: t("Role") }), h("dd", null, [LP.badge(me.role === "superuser" ? t("Superuser") : t("Operator"), "accent")]),
          h("dt", { text: t("Duration") }), h("dd", { text: t("12 hours from sign-in, 15 minutes without activity") })
        ]),
        h("p", { class: "muted mt-4 text-[13px]", text: t("To sign out, use your name in the top bar.") }),
        h("div", { class: "mt-5 border-t border-line pt-4" }, [
          h("p", { class: "muted mb-3 text-[13px]", text: t("Lost a device, or think someone else has your session? Close all of them, on every device.") }),
          h("button", { class: "btn btn-danger", type: "button", text: t("Close all my sessions"), on: { click: closeAll } })
        ])
      ])
    ]));
    root.appendChild(secondFactorCard());
  }

  // secondFactorCard makes new recovery codes for a superuser whose second factor is active. It needs a
  // current code from the authenticator, and shows the new codes once.
  function secondFactorCard() {
    var err = h("div", { class: "msg msg-error", role: "alert" });
    var result = h("pre", { class: "block font-mono text-[13px]" });
    var code = h("input", { class: "input font-mono", name: "code", inputmode: "numeric", autocomplete: "one-time-code", "aria-label": t("Code from the app") });
    var go = h("button", { class: "btn", type: "submit", text: t("New recovery codes") });
    var form = h("form", { class: "form max-w-md" }, [
      LP.field(t("Code from the app"), code).node,
      h("div", { class: "flex items-center justify-between gap-3" }, [err, go])
    ]);
    form.addEventListener("submit", function (event) {
      event.preventDefault();
      err.textContent = "";
      LP.api("POST", "/account/2fa/recovery-codes", { code: code.value.trim() }).then(function (res) {
        code.value = "";
        if (!res.ok) { err.textContent = LP.errorText(res, t("The code is not valid.")); return; }
        result.textContent = (res.data.recoveryCodes || []).join("\n");
        LP.notify("ok", t("New recovery codes"), t("The old ones no longer work."));
      });
    });
    return h("div", { class: "card mt-4" }, [
      h("div", { class: "card-head" }, [h("h2", { text: t("Second factor") })]),
      h("p", { class: "muted mb-3 text-[13px]", text: t("Recovery codes sign you in once, in place of an app code. Making new ones ends the old ones.") }),
      form,
      result
    ]);
  }

  // closeAll ends every session of this account, this one included. The panel then shows the sign-in form.
  function closeAll() {
    LP.confirm({
      title: t("Close all my sessions?"),
      text: t("You will be signed out on every device, including this one."),
      confirmLabel: t("Close all sessions"),
      danger: true
    }).then(function (yes) {
      if (!yes) { return; }
      LP.api("POST", "/account/sessions/revoke-all").then(function (res) {
        if (!res.ok) { LP.notify("error", t("Could not close the sessions."), LP.errorText(res, "")); return; }
        window.location.reload();
      });
    });
  }

  LP.screens.account = { title: "My account", render: render };
})();
