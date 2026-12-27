package gapi

import (
	"html/template"
	"net/http"
	"strconv"

	"github.com/satvikmpatil/simplebank/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// VerifyEmailPage is the human-facing page that the link in the verification email
// opens. GET only shows a confirm button; the code is used on POST. That way email
// security scanners that pre-open links cannot use the code up before the user clicks.
// API clients keep using GET /v1/verify_email.
func (server *Server) VerifyEmailPage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		// the secret code is in the URL: never send it to other sites as a Referer
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")

		switch r.Method {
		case http.MethodGet:
			renderVerifyPage(w, http.StatusOK, verifyPageData{
				Confirm:    true,
				EmailID:    r.URL.Query().Get("email_id"),
				SecretCode: r.URL.Query().Get("secret_code"),
			})
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
			if err := r.ParseForm(); err != nil {
				renderVerifyPage(w, http.StatusBadRequest, verifyPageData{Message: "This link is invalid."})
				return
			}
			emailID, err := strconv.ParseInt(r.PostForm.Get("email_id"), 10, 64)
			if err != nil {
				renderVerifyPage(w, http.StatusBadRequest, verifyPageData{Message: "This link is invalid."})
				return
			}
			_, err = server.VerifyEmail(r.Context(), &pb.VerifyEmailRequest{
				EmailId:    emailID,
				SecretCode: r.PostForm.Get("secret_code"),
			})
			switch status.Code(err) {
			case codes.OK:
				renderVerifyPage(w, http.StatusOK, verifyPageData{Success: true, Message: "Your email address is verified. You can close this page."})
			case codes.InvalidArgument:
				renderVerifyPage(w, http.StatusBadRequest, verifyPageData{Message: "This link is invalid, already used or expired. Log in and request a new verification email."})
			default:
				renderVerifyPage(w, http.StatusInternalServerError, verifyPageData{Message: "Something went wrong. Please try again later."})
			}
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

type verifyPageData struct {
	Confirm    bool
	Success    bool
	Message    string
	EmailID    string
	SecretCode string
}

func renderVerifyPage(w http.ResponseWriter, code int, data verifyPageData) {
	w.WriteHeader(code)
	_ = verifyPageTemplate.Execute(w, data) // html/template escapes every value
}

var verifyPageTemplate = template.Must(template.New("verify").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Verify email · Simple Bank</title>
<style>
  body { font-family: system-ui, sans-serif; background: #f4f5f7; margin: 0; display: grid; place-items: center; min-height: 100vh; }
  main { background: #fff; padding: 2rem 2.5rem; border-radius: 12px; box-shadow: 0 2px 12px rgba(0,0,0,.08); max-width: 26rem; text-align: center; }
  h1 { font-size: 1.3rem; margin: 0 0 1rem; }
  p { color: #444; line-height: 1.5; }
  button { font-size: 1rem; padding: .7rem 1.6rem; border: 0; border-radius: 8px; background: #1a56db; color: #fff; cursor: pointer; }
  .ok { color: #057a55; } .err { color: #c81e1e; }
</style>
</head>
<body>
<main>
  <h1>Simple Bank</h1>
  {{if .Confirm}}
    <p>Click the button to verify your email address.</p>
    <form method="post" action="verify_email">
      <input type="hidden" name="email_id" value="{{.EmailID}}">
      <input type="hidden" name="secret_code" value="{{.SecretCode}}">
      <button type="submit">Verify my email</button>
    </form>
  {{else}}
    <p class="{{if .Success}}ok{{else}}err{{end}}">{{.Message}}</p>
  {{end}}
</main>
</body>
</html>
`))
