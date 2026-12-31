package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/alarm"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/gmail"
)

// What is normal for one company. Above it, the operators get a mail.
const (
	watchTicks      = 4 // once a minute
	calmReportsHour = 500
	calmPending     = 10 * time.Minute
	calmTempFiles   = 2000
	calmTempBytes   = 10 << 30
)

func newBell(cfg config.Worker, log *slog.Logger) *alarm.Bell {
	if !cfg.Support.Enabled() {
		log.Warn("no mail account or SUPPORT_EMAIL_TO: alarms are only logged")
		return alarm.New(log, nil, cfg.Site, time.Now)
	}
	client := gmail.New(gmail.Credentials{
		ClientID: cfg.Support.GmailClientID, ClientSecret: cfg.Support.GmailClientSecret, RefreshToken: cfg.Support.GmailRefreshToken,
	}, cfg.Support.GmailURL, time.Now)
	return alarm.New(log, func(ctx context.Context, key, subject, text string) error {
		return client.Send(ctx, key, gmail.Email{To: cfg.Support.To, Subject: subject, Text: text})
	}, cfg.Site, time.Now)
}

// watch looks at the public reports of one tenant.
func (w *worker) watch(ctx context.Context, tenantID uuid.UUID) {
	now := time.Now().UTC()
	var reports, suspicious int
	var oldest *time.Time
	err := w.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) (err error) {
		reports, suspicious, oldest, err = w.issues.Pressure(ctx, now.Add(-time.Hour))
		return err
	})
	if err != nil {
		w.log.Error("watching public reports failed", slogTenant(tenantID), slog.String("error", err.Error()))
		return
	}
	id := tenantID.String()
	if reports > calmReportsHour {
		w.bell.Raise(ctx, "reports:"+id, "QR bildirimleri çok arttı",
			fmt.Sprintf("Son bir saatte QR etiketlerinden %d bildirim geldi. Normal sınır %d.", reports, calmReportsHour))
	}
	if suspicious > 0 {
		w.bell.Raise(ctx, "suspicious:"+id, "Şüpheli bildirimler bekliyor",
			fmt.Sprintf("Saatlik sınırı aşan %d bildirim karar bekliyor. QMS ekranındaki Suspicious sekmesinden toplu olarak kabul edebilir ya da reddedebilirsiniz.", suspicious))
	}
	if oldest != nil && now.Sub(*oldest) > calmPending {
		w.bell.Raise(ctx, "pending:"+id, "Fotoğraf kontrolü gecikiyor",
			fmt.Sprintf("Fotoğraflı bir bildirim %d dakikadır kontrol bekliyor. Yöneticiler bu bildirimleri henüz görmüyor.", int(now.Sub(*oldest).Minutes())))
	}
}

// watchStorage looks at the uploads that nobody has sent in yet.
func (w *worker) watchStorage(ctx context.Context, tenantID uuid.UUID, files int, bytes int64) {
	if files > calmTempFiles || bytes > calmTempBytes {
		w.bell.Raise(ctx, "storage:"+tenantID.String(), "Depolama hızla büyüyor",
			fmt.Sprintf("Bildirime bağlanmamış %d dosya var, toplam %.1f GB. 24 saati geçenler kendiliğinden silinir.", files, float64(bytes)/(1<<30)))
	}
}
