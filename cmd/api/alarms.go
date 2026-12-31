package main

import (
	"context"
	"fmt"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/alarm"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/gmail"
)

// refusedPerMinute is far more than what people cause who lose their connection or wait too long.
const refusedPerMinute = 300

func refusedWords(n int64) (subject, text string) {
	return "QR sayfasına saldırı olabilir",
		fmt.Sprintf("Son bir dakikada QR sayfasının arkasındaki %d istek reddedildi. Normal sınır %d.", n, refusedPerMinute)
}

// alarmMail sends alarms to the inbox of the support team, if there is one.
func alarmMail(cfg config.Support, client *gmail.Client) alarm.Mail {
	if !cfg.Enabled() {
		return nil
	}
	return func(ctx context.Context, key, subject, text string) error {
		return client.Send(ctx, key, gmail.Email{To: cfg.To, Subject: subject, Text: text})
	}
}
