// Accepting an invitation to a superuser account. The token comes in the page's address after the #,
// which a browser never sends to the server. The password is chosen here and never shown again.
(function () {
  "use strict";
  var LP = window.LP;
  var t = LP.t;
  var form = document.getElementById("invite-form");
  var message = document.getElementById("invite-message");
  var submit = document.getElementById("invite-submit");

  function token() {
    var m = /(?:^#|&)token=([^&]+)/.exec(window.location.hash);
    return m ? decodeURIComponent(m[1]) : "";
  }

  form.addEventListener("submit", function (event) {
    event.preventDefault();
    message.className = "msg";
    message.textContent = "";
    if (form.password.value !== form.repeat.value) {
      message.className = "msg msg-error";
      message.textContent = t("The two passwords do not match.");
      return;
    }
    if (!token()) {
      message.className = "msg msg-error";
      message.textContent = t("This invitation link is incomplete. Ask for a new invitation.");
      return;
    }
    submit.disabled = true;
    fetch("/invite/accept", {
      method: "POST",
      credentials: "omit",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token: token(), password: form.password.value })
    }).then(function (response) {
      return response.json().catch(function () { return {}; }).then(function (data) {
        form.password.value = "";
        form.repeat.value = "";
        if (response.ok) {
          form.hidden = true;
          message.className = "msg";
          message.textContent = t("Your password is set. Go to the sign-in page to continue.");
          var back = document.createElement("a");
          back.href = "/";
          back.textContent = t("Sign in");
          message.appendChild(document.createElement("br"));
          message.appendChild(back);
          return;
        }
        message.className = "msg msg-error";
        message.textContent = data.error || t("The invitation could not be accepted.");
        submit.disabled = false;
      });
    }, function () {
      message.className = "msg msg-error";
      message.textContent = t("No connection to the server.");
      submit.disabled = false;
    });
  });
})();
