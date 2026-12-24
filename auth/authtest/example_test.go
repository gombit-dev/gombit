package authtest_test

import (
	"context"
	"fmt"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/auth/authtest"
)

func ExampleMailer() {
	mail := &authtest.Mailer{}
	// An app made with framework.WithAuthMailer(mail) sends this when
	// ada@example.com registers.
	_ = mail.Send(context.Background(), auth.Message{Kind: auth.MessageVerifyEmail, To: "ada@example.com", Token: "the-token"})

	msg, ok := mail.Last("ada@example.com")
	if !ok || msg.Kind != auth.MessageVerifyEmail {
		fmt.Printf("last message = %+v\n", msg)
		return
	}
	fmt.Println(msg.Token)
	// Output: the-token
}
