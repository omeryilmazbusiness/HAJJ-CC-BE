# Hajj-cc-be — Backend Analizi ve Modül Yol Haritası

Kaynak: `Hac360_Teknik_Analiz_Dokumani.pdf` (v1.1, 31 sayfa). Bu belge o dokümanı
backend açısından değerlendirir, **birden çok şirkete satılabilir** bir ürün için
gereken değişiklikleri belirler ve geliştirme sırasını sabitler.

## 1. Sonuç

PDF, tek bir müşteri (Peken & Fonten) için yazılmış sağlam bir iş analizidir:
hiyerarşi, yaşam döngüsü, SLA ve QMS akışları net. Ancak ürün olarak satılacak bir
backend için üç şeyin değişmesi gerekiyor:

1. **Şirket düzeyinde kiracılık (tenant) hiç yok.** Bütün veri modeli tek şirket
   varsayıyor. Bu sonradan eklenemez; ilk tablodan önce kurulmalı.
2. **Sprint sırası bağımlılıklarla çelişiyor** (aşağıda, madde 3).
3. **Katman-öncelikli repo yapısı** (`internal/domain`, `internal/app`, ...) 13
   modüllü bir üründe modüller arası sınırı koruyamaz. Modül-öncelikli yapıya
   geçildi.

## 2. PDF'te doğru olan ve aynen korunanlar

- Hiyerarşi: GPM → Sector GM → Region Supervisor → Camp Manager → Amir; çapraz
  roller QMS Inspector, Contractor Admin, Pilgrim.
- "Yukarıyı okuma yasak" kuralı ve yetki devriyle kullanıcı oluşturma (oluşturulan
  kullanıcının kapsamı, oluşturanın kapsamının alt kümesi olmalı).
- PRE / PRO / POST yaşam döngüsü ve faz geçiş kapıları.
- Çadır taksonomisi, paket sınıfları, bileşen başına yüklenici.
- SLA profilleri ve eskalasyon zinciri; QMS → AI → Issue → Task akışı.
- Heksagonal mimari ve SOLID notları (ilke olarak; klasör yapısı hariç).

## 3. Tespit edilen boşluklar ve çelişkiler

| # | Bulgu | PDF'teki yeri | Karar |
|---|-------|---------------|-------|
| 1 | Şirket düzeyinde kiracılık yok. "Soft multi-tenant" yalnızca yüklenici portalının filtresi. | §6.4.8, §17 | Her kiracı tablosunda `tenant_id` + PostgreSQL RLS. Modül 1. |
| 2 | "GPM global görür" ve "Super Admin platformu yönetir" tek şirket varsayar. | §3.1 | GPM **kiracı içinde** globaldir. Super Admin ikiye ayrılır: platform operatörü (biz) ve kiracı yöneticisi (müşteri). |
| 3 | RLS "opsiyonel ikinci savunma hattı" ve açık karar olarak bırakılmış. | §9.2, §17 | Kiracı yalıtımı için **zorunlu**. Unutulan bir `WHERE` başka şirketin verisini sızdırmamalı. Hiyerarşik kapsam ise uygulama katmanında kalır. |
| 4 | Rol kodları koda gömülü: `HasRole("GPM")`. Aynı doküman rollerin veritabanında dinamik olmasını istiyor. | §9.2 | Kod yalnızca izinleri (`task.create`) ve kapsam düzeyini bilir; rol adları kiracıya ait veridir. |
| 5 | Token kapsam listelerini taşıyor (`camp_ids[]` ...). Bir yöneticinin yüzlerce kampı olabilir; kapsam değişince eski token geçerli kalır. | §3.2 | Token kullanıcı + kiracı + kapsam sürümünü taşır; kapsam sunucuda çözülür. |
| 6 | SLA worker `warn_sent`, `breached_handled`, `last_escalation_at` alanlarını sorguluyor; `tasks` DDL'inde yoklar. | §11.3 ↔ §8.2 | Task şemasına eklenecek (Modül 4). |
| 7 | Issue durumu bir yerde `pending_ai`, bir yerde `classified_pending`. | §12 ↔ §10.5 | Tek durum makinesi tanımlanacak (Modül 7). |
| 8 | Olay yayını hatası yutuluyor: `_ = uc.Bus.Publish(...)`. Bildirim ve eskalasyon sessizce kaybolur. | §13 | Transactional outbox (Modül 4). |
| 9 | `season_year` her yerde düz sayı; "Engagement N—1 Season" deniyor ama `seasons` tablosu yok. | §8.1, §8.3 | Season, Topology modülünde birinci sınıf varlık. |
| 10 | QMS (S7) "yüklenici görünür" diyor; yüklenici–bileşen eşlemesi S10'da. | §18, AC-06 | Yüklenici çekirdeği (firma + bileşen ataması) QMS ile birlikte; tam profil sonra. |
| 11 | Offline "MVP için zorunlu" (risk tablosu) ama S12'de (MVP dışı). | §17 ↔ §18 | Sunucu tarafı ön koşulu — istemci üretimli ID ve idempotent yazma — Modül 4'ten itibaren her yazma uç noktasında. İstemci senkronu frontend işidir. |
| 12 | Audit log (AC-12) ve Planlama & Standartlar (§5.1, kapılar) hiçbir sprintte yok. | §18, §19 | Audit, Identity ile birlikte başlar. Planlama ayrı modül (M13). |
| 13 | Pilgrim "JWT değil, sofa_session_token" kullanıyor ama token'ın kiracıya nasıl bağlandığı tanımsız. | §3.2 | QR kodu kiracıyı da çözer (Modül 6 ve 11). |

## 4. Çok kiracılı mimari kararları

**Model: paylaşımlı veritabanı, paylaşımlı şema, satır düzeyinde yalıtım.**
Şirket başına ayrı veritabanı, onlarca müşteride migration ve operasyon yükünü
çarpar; bu ürünün veri hacmi (şirket başına on binlerce çadır, yüz binlerce görev)
bunu gerektirmez. İleride büyük bir müşteri ayrı veritabanı isterse, `tenant_id`
her satırda olduğu için veri taşınabilir.

- Her kiracı tablosunda `tenant_id uuid NOT NULL`; tablo
  `app_enable_tenant_rls('tablo')` ile korunur (`FORCE ROW LEVEL SECURITY`).
- Kiracı, transaction başına bağlanır: `set_config('app.tenant_id', ..., true)`.
  Transaction bitince bağlantı havuzuna kiracı bilgisi sızmaz.
- Kiracı bağlanmamışsa politika **hiçbir satır** göstermez (fail closed).
- İki veritabanı rolü: şema sahibi (yalnızca migration) ve kısıtlı API rolü. API,
  süper kullanıcı veya `BYPASSRLS` rolüyle başlatılırsa **çalışmayı reddeder**.
- Bir test, `tenant_id` kolonu olup RLS'i zorlanmamış tablo bulursa kırılır. Yeni
  bir modül yalıtımı unutamaz.
- İki API yüzeyi: **kontrol düzlemi** `/platform/v1` (biz; kiracı açma, askıya
  alma) ve **kiracı düzlemi** `/api/v1` (müşteri kullanıcıları). Kiracı önce alt
  alan adından (`peken.example.com`), yoksa `X-Tenant` başlığından çözülür.

Kiracıya göre değişmesi gereken her şey **veridir, kod değil**: roller ve izin
atamaları, hiyerarşi düzeylerinin adları, SLA profilleri, checklist şablonları,
dil ve saat dilimi.

## 5. Mimari

Modüler monolit, modül-öncelikli heksagonal yapı:

```
cmd/api, cmd/migrate           bileşim kökü (bağımlılıklar yalnızca burada bağlanır)
internal/<modül>/domain        iş kuralları; I/O yok
internal/<modül>/app           kullanım senaryoları; dar, tüketici tarafı port'lar
internal/<modül>/adapter/...   http, postgres, ...
internal/platform              config, httpx, pg (teknik altyapı)
internal/shared                apperr, tenantctx (paylaşılan çekirdek)
migrations                     ileri yönlü SQL, binary'ye gömülü
```

Kurallar `arch_test.go` ile her test çalıştırmasında doğrulanır:

- `domain` yalnızca yan etkisiz standart kütüphane, `uuid` ve `shared` içe aktarır.
- `app`; HTTP, SQL sürücüsü veya adapter bilmez.
- Bir modül başka bir modülün `domain` veya `adapter` paketine dokunamaz.
- `platform` ve `shared` hiçbir iş modülünü bilmez.

Neden mikroservis değil: 2–3 Go geliştiricili bir ekip için dağıtık transaction ve
operasyon maliyeti getirir. Modül sınırları derleme zamanında korunduğu için bir
modül (örn. AI worker) gerektiğinde ayrı süreç olarak çıkarılabilir.

## 6. Öncelik sırasına göre özellikler

**P0 — Onsuz hiçbir şey çalışmaz**
kiracı yönetimi ve veri yalıtımı · giriş, token, oturum · dinamik rol ve izinler ·
audit log · organizasyon topolojisi (sezon, sektör, bölge, kamp, çadır) ·
hiyerarşik kapsam koruması · yetki devriyle kullanıcı oluşturma

**P1 — İlk sezonun değeri (MVP)**
görev yönetimi · SLA ve eskalasyon · günlük ilerleme ve checklist · medya yükleme
ve QR · QMS denetimi ve issue · yüklenici çekirdeği · AI sınıflandırma

**P2 — Büyüme**
tam yüklenici profili ve portalı · hedefli duyurular ve okundu bilgisi · hacı
asistanı · komuta paneli ve raporlar · planlama ve standartlar · kiracı paketleri
ve özellik yetkilendirmesi

## 7. Modül yol haritası

| # | Modül | İçerik | Bağımlı olduğu |
|---|-------|--------|----------------|
| M1 | Platform çekirdeği + Tenancy | kiracı yaşam döngüsü, RLS altyapısı, HTTP/DB/config çekirdeği, migration aracı | — |
| M2 | Identity & Access | giriş, JWT + refresh rotasyonu, kiracıya özel roller, izin kataloğu, audit log | M1 |
| M3 | Organization Topology | sezon, sektör, bölge, kamp, çadır, paket; kapsam koruması; yetki devriyle kullanıcı oluşturma | M2 |
| M4 | Work Management | görev, atama, SLA profilleri, eskalasyon worker'ı, outbox | M3 |
| M5 | Progress & Checklist | şablon sürümleme, günlük gönderim, yüzde toplama | M3 |
| M6 | Media & QR | presigned yükleme, QR etiketleri ve çözümleme | M3 |
| M7 | QMS & Issues | denetim, issue durum makinesi, yüklenici çekirdeği, issue → görev | M4, M6 |
| M8 | AI Classification | `ai_jobs` worker'ı, kategori/önem, düşük güvende insan onayı | M7 |
| M9 | Contractor Profiles | profil, sözleşme, belge, portföy, KPI, portal | M7 |
| M10 | Announcements | hedefleme, okundu bilgisi | M3 |
| M11 | Pilgrim | sofa oturumu, rehber, talep | M6 |
| M12 | Command Dashboard | toplamlar, raporlar | M4–M9 |
| M13 | Planning & Standards | paket şartnamesi, çizim, izin, faz kapıları | M3 |

PDF'in sprint planına göre farklar: kiracılık en başa geldi; audit log M2'ye
alındı; yüklenici çekirdeği M7'ye çekildi; Planning & Standards plana eklendi.

## 8. Açık kararlar (ürün sahibi)

PDF §17'deki açık kararlar geçerliliğini koruyor. Kiracılık nedeniyle eklenenler:

- Kiracı adresleme: alt alan adı mı (`peken.urun.com`), tek alan adı + giriş
  ekranında şirket seçimi mi? Backend ikisini de destekliyor.
- Bir kişi birden çok şirkette kullanıcı olabilir mi (örn. iki firmayla çalışan
  denetçi)? Varsayım: kullanıcı tek kiracıya aittir.
- Paket/lisans modeli: hangi modüller hangi pakette? M2–M3 sonrasına ertelendi.
- KSA veri yerleşimi zorunluysa, bölge başına ayrı kurulum gerekir; mimari buna
  engel değil.
