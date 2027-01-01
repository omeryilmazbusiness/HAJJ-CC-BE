package domain

import "strings"

// English is for every phone whose language is not among the words.
const English = "en"

// Language picks the words for the language of a phone: "ar-SA" is Arabic.
func Language(tag string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	if base == "in" { // what older Android phones call Indonesian
		base = "id"
	}
	if _, ok := words[base]; ok {
		return base
	}
	return English
}

var words = map[string]map[string]string{
	"en": {
		IssueNew: "New issue", IssueUp: "An issue needs you", IssueBack: "Issue sent back to you",
		IssueSolved: "Issue solved", IssueDeclined: "Report closed without work",
		TaskNew: "New task for you", WorkCheck: "Work to check", TaskBack: "Work sent back to you",
		TaskDone: "Your work is approved", TaskSoon: "Task is due soon", TaskLate: "Task is overdue",
		NewsNormal: "Announcement", NewsUrgent: "Urgent", wordCamp: "Camp", wordTent: "Tent",
	},
	"ar": {
		IssueNew: "مشكلة جديدة", IssueUp: "مشكلة بحاجة إليك", IssueBack: "أُعيدت المشكلة إليك",
		IssueSolved: "تم حل المشكلة", IssueDeclined: "أُغلق البلاغ دون عمل",
		TaskNew: "مهمة جديدة لك", WorkCheck: "عمل بانتظار تحققك", TaskBack: "أُعيد العمل إليك",
		TaskDone: "تم اعتماد عملك", TaskSoon: "اقترب موعد المهمة", TaskLate: "تأخرت المهمة",
		NewsNormal: "إعلان", NewsUrgent: "عاجل", wordCamp: "مخيم", wordTent: "خيمة",
	},
	"tr": {
		IssueNew: "Yeni sorun", IssueUp: "Bir sorun seni bekliyor", IssueBack: "Sorun sana geri gönderildi",
		IssueSolved: "Sorun çözüldü", IssueDeclined: "Bildirim işlem yapılmadan kapatıldı",
		TaskNew: "Yeni görevin var", WorkCheck: "Kontrol edilecek iş var", TaskBack: "İş sana geri gönderildi",
		TaskDone: "İşin onaylandı", TaskSoon: "Görevin süresi dolmak üzere", TaskLate: "Görevin süresi geçti",
		NewsNormal: "Duyuru", NewsUrgent: "Acil", wordCamp: "Kamp", wordTent: "Çadır",
	},
	"ur": {
		IssueNew: "نیا مسئلہ", IssueUp: "ایک مسئلہ آپ کا منتظر ہے", IssueBack: "مسئلہ آپ کو واپس بھیجا گیا",
		IssueSolved: "مسئلہ حل ہو گیا", IssueDeclined: "رپورٹ بغیر کارروائی کے بند کر دی گئی",
		TaskNew: "آپ کے لیے نیا کام", WorkCheck: "کام جانچنا ہے", TaskBack: "کام آپ کو واپس بھیجا گیا",
		TaskDone: "آپ کا کام منظور ہو گیا", TaskSoon: "کام کا وقت ختم ہونے والا ہے", TaskLate: "کام کا وقت گزر گیا",
		NewsNormal: "اعلان", NewsUrgent: "فوری", wordCamp: "کیمپ", wordTent: "خیمہ",
	},
	"hi": {
		IssueNew: "नई समस्या", IssueUp: "एक समस्या को आपकी ज़रूरत है", IssueBack: "समस्या आपको वापस भेजी गई",
		IssueSolved: "समस्या हल हो गई", IssueDeclined: "रिपोर्ट बिना काम के बंद की गई",
		TaskNew: "आपके लिए नया काम", WorkCheck: "काम की जाँच करनी है", TaskBack: "काम आपको वापस भेजा गया",
		TaskDone: "आपका काम मंज़ूर हुआ", TaskSoon: "काम का समय पूरा होने वाला है", TaskLate: "काम का समय निकल गया",
		NewsNormal: "घोषणा", NewsUrgent: "ज़रूरी", wordCamp: "कैंप", wordTent: "टेंट",
	},
	"bn": {
		IssueNew: "নতুন সমস্যা", IssueUp: "একটি সমস্যা আপনার অপেক্ষায়", IssueBack: "সমস্যাটি আপনার কাছে ফেরত এসেছে",
		IssueSolved: "সমস্যার সমাধান হয়েছে", IssueDeclined: "কাজ ছাড়াই রিপোর্ট বন্ধ করা হয়েছে",
		TaskNew: "আপনার জন্য নতুন কাজ", WorkCheck: "কাজ যাচাই করতে হবে", TaskBack: "কাজটি আপনার কাছে ফেরত এসেছে",
		TaskDone: "আপনার কাজ অনুমোদিত হয়েছে", TaskSoon: "কাজের সময় শেষ হয়ে আসছে", TaskLate: "কাজের সময় পেরিয়ে গেছে",
		NewsNormal: "ঘোষণা", NewsUrgent: "জরুরি", wordCamp: "ক্যাম্প", wordTent: "তাঁবু",
	},
	"id": {
		IssueNew: "Masalah baru", IssueUp: "Ada masalah yang menunggu Anda", IssueBack: "Masalah dikembalikan kepada Anda",
		IssueSolved: "Masalah selesai", IssueDeclined: "Laporan ditutup tanpa tindakan",
		TaskNew: "Tugas baru untuk Anda", WorkCheck: "Ada pekerjaan untuk diperiksa", TaskBack: "Pekerjaan dikembalikan kepada Anda",
		TaskDone: "Pekerjaan Anda disetujui", TaskSoon: "Tenggat tugas sudah dekat", TaskLate: "Tugas melewati tenggat",
		NewsNormal: "Pengumuman", NewsUrgent: "Penting", wordCamp: "Kamp", wordTent: "Tenda",
	},
	"fr": {
		IssueNew: "Nouveau problème", IssueUp: "Un problème vous attend", IssueBack: "Problème renvoyé vers vous",
		IssueSolved: "Problème résolu", IssueDeclined: "Signalement clos sans intervention",
		TaskNew: "Nouvelle tâche pour vous", WorkCheck: "Travail à vérifier", TaskBack: "Travail renvoyé vers vous",
		TaskDone: "Votre travail est validé", TaskSoon: "Tâche bientôt à échéance", TaskLate: "Tâche en retard",
		NewsNormal: "Annonce", NewsUrgent: "Urgent", wordCamp: "Camp", wordTent: "Tente",
	},
}

// problems are the titles that the app gives a report with one tap.
var problems = map[string]map[string]string{
	"Cooling": {
		"ar": "التبريد", "tr": "Soğutma", "ur": "کولنگ", "hi": "कूलिंग", "bn": "শীতলীকরণ", "id": "Pendingin", "fr": "Climatisation",
	},
	"Water": {
		"ar": "المياه", "tr": "Su", "ur": "پانی", "hi": "पानी", "bn": "পানি", "id": "Air", "fr": "Eau",
	},
	"Power": {
		"ar": "الكهرباء", "tr": "Elektrik", "ur": "بجلی", "hi": "बिजली", "bn": "বিদ্যুৎ", "id": "Listrik", "fr": "Électricité",
	},
	"Light": {
		"ar": "الإضاءة", "tr": "Aydınlatma", "ur": "روشنی", "hi": "रोशनी", "bn": "আলো", "id": "Lampu", "fr": "Éclairage",
	},
	"Fire safety": {
		"ar": "السلامة", "tr": "Yangın güvenliği", "ur": "آگ سے حفاظت", "hi": "अग्नि सुरक्षा", "bn": "অগ্নি নিরাপত্তা", "id": "Keselamatan kebakaran", "fr": "Sécurité incendie",
	},
	"Toilets": {
		"ar": "المراحيض", "tr": "Tuvaletler", "ur": "بیت الخلا", "hi": "शौचालय", "bn": "টয়লেট", "id": "Toilet", "fr": "Toilettes",
	},
}
