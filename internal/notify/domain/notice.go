package domain

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// What a notice is about, and what the app opens for it.
const (
	AboutIssue        = "issue"
	AboutTask         = "task"
	AboutAnnouncement = "announcement"
)

// What a notice says.
const (
	IssueNew       = "issue_new"
	IssueUp        = "issue_up"
	IssueBack      = "issue_back"
	IssueSolved    = "issue_solved"
	IssueDeclined  = "issue_declined"
	TaskNew        = "task_new"
	WorkCheck      = "work_check"
	TaskBack       = "task_back"
	TaskDone       = "task_done"
	TaskSoon       = "task_soon"
	TaskLate       = "task_late"
	NewsNormal     = "news"
	NewsUrgent     = "news_urgent"
	wordCamp       = "camp"
	wordTent       = "tent"
	maxTitleLength = 120
	maxBodyLength  = 400
)

// Place is where it happened; zero values are left out.
type Place struct {
	Region string
	Camp   string
	Tent   int
}

// Notice is one thing that some people should know, before it is put in words.
type Notice struct {
	Kind    string
	About   string
	Subject uuid.UUID
	// What is the title of the issue, task or announcement, WhatAR the same in
	// Arabic where there is one.
	What, WhatAR string
	// Note is what somebody wrote about it.
	Note   string
	Place  Place
	Urgent bool
	To     []uuid.UUID
}

// Message is a notice for one phone, in its language.
type Message struct {
	ID        uuid.UUID
	Device    Device
	Title     string
	Body      string
	About     string
	Subject   uuid.UUID
	Urgent    bool
	Attempts  int
	CreatedAt time.Time
}

// Words puts the notice into the language of a phone. What people wrote
// stays as they wrote it.
func (n Notice) Words(language string) (title, body string) {
	lang := Language(language)
	say := func(key string) string { return words[lang][key] }

	what := n.What
	if known, ok := problems[n.What]; ok && known[lang] != "" {
		what = known[lang]
	} else if lang == "ar" && n.WhatAR != "" {
		what = n.WhatAR
	}
	if n.About == AboutAnnouncement {
		title = say(n.Kind) + ": " + what
		// The screens write the title again when there is no text.
		if n.Note != n.What {
			body = n.Note
		}
		return cut(title, maxTitleLength), cut(body, maxBodyLength)
	}

	parts := []string{what}
	if p := n.Place; p.Camp != "" {
		where := say(wordCamp) + " " + p.Camp
		if p.Tent > 0 {
			where += ", " + say(wordTent) + " " + tentNumber(p.Tent)
		}
		parts = append(parts, where)
	} else if p.Region != "" {
		parts = append(parts, p.Region)
	}
	body = strings.Join(parts, " · ")
	if n.Note != "" {
		body += "\n" + n.Note
	}
	return say(n.Kind), cut(body, maxBodyLength)
}

func tentNumber(n int) string {
	s := strconv.Itoa(n)
	return strings.Repeat("0", max(0, 3-len(s))) + s
}

func cut(s string, most int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= most {
		return string(r)
	}
	return string(r[:most-1]) + "…"
}

// Retry limits: a phone that is off gets it from Google or Apple later; this
// is only for when those cannot be reached.
const (
	MaxAttempts = 8
	KeepFor     = 12 * time.Hour
)

// RetryAfter is how long to wait after so many tries.
func RetryAfter(attempts int) time.Duration {
	return min(time.Duration(1<<min(attempts, 10))*15*time.Second, 30*time.Minute)
}
