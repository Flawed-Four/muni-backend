package usecase

import (
	"fmt"
	"math"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

const verificationSubject = "Your Muni verification code"

// verificationEmail is the message that carries a sign-up code. It leaves out
// the name given at sign-up: anyone can register any address, so the name
// would let a stranger put their own text into mail we send. Only the code
// (digits) and the validity are filled in, so the HTML needs no escaping. The
// code stays out of the subject, which notifications show on a locked screen.
func verificationEmail(to, code string, ttl time.Duration) domain.Email {
	validity := formatValidity(ttl)
	text := fmt.Sprintf(`Your Muni verification code is:

%s

Enter it in the app to finish creating your account. The code expires in %s.

If you did not create a Muni account, you can ignore this email.
`, code, validity)

	html := fmt.Sprintf(`<!DOCTYPE html>
<html>
<body style="margin:0;padding:24px;font-family:Arial,Helvetica,sans-serif;color:#1f2933;">
<p>Your Muni verification code is:</p>
<p style="font-size:32px;font-weight:bold;letter-spacing:6px;margin:16px 0;">%s</p>
<p>Enter it in the app to finish creating your account. The code expires in %s.</p>
<p style="color:#6b7280;font-size:13px;">If you did not create a Muni account, you can ignore this email.</p>
</body>
</html>
`, code, validity)

	return domain.Email{To: to, Subject: verificationSubject, Text: text, HTML: html}
}

// formatValidity rounds ttl up to whole minutes, so a TTL under a minute
// still reads as "1 minute" rather than "0 minutes".
func formatValidity(ttl time.Duration) string {
	minutes := int(math.Ceil(ttl.Minutes()))
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}
