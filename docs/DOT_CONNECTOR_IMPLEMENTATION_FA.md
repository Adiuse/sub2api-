# Dot Connector — وضعیت توسعه و ممیزی PR7

مبنای شاخه: `18a6583fb1cd846f8604dccf5bac129501bfd82d`؛ main: `a808bfac65d1466d273262198cb84bf9098a6ad8`.

## نتیجه و مرز فعلی

این تغییر **زیرساخت داخلی Journal** است، نه Dot Connector عملیاتی. هیچ عملیات جدید شبکه‌ای به Browser Agent، Gateway، Scheduler، UI یا OpenCode اضافه نشده است. هیچ حساب واقعی استفاده نشده؛ هیچ secret/cookie/token استخراج نشده؛ هیچ fallback یا مدل جایگزین وجود ندارد. بسته‌ی `dotconnector` هنوز مسیر اجرایی متصل به سرویس ندارد و نباید به‌عنوان قابلیت فعال معرفی شود.

دو سند تحقیقاتی قبلی مسیرهای غیررسمی پروژه‌های منتخب را گزارش کرده‌اند. وجود این مسیرها در OSS به معنی مجوز استفاده یا قرارداد پایدار نیست. مستندات رسمی OpenAI ابزار [Secure MCP Tunnel](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels) و [MCP Events](https://developers.openai.com/plugins/build/mcp-events) را برای اتصال ابزارها و رویدادها معرفی می‌کنند؛ [شرایط دسترسی MCP سفارشی](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt) و [شرایط سرویس](https://openai.com/policies/terms-of-use/) محدودیت‌هایی دارند. فراخوانی endpoint داخلی غیرمستند و استخراج خودکار تاریخچه‌ی ChatGPT به‌عنوان یک transport مجاز پیاده نشده است. چون الزام فعلی همچنین Custom MCP و مسیر جایگزین را منع کرده است، ارتباط واقعی Dot هنوز مسیر مجاز اثبات‌شده‌ای ندارد. برای ادامه باید قرارداد مجاز upstream مشخص شود؛ آزمون ساختگی یا تأیید مالک به‌تنهایی این شکاف را نمی‌بندد.

## مبدأ و استفاده

| مبدأ و کامیت | فایل و تابع | وابستگی و auth | تصمیم و مقصد | تست |
|---|---|---|---|---|
| Agent Tincan `e71638d20cde9e94a9c77b7dbb35cf83c23499b1` | `internal/history/web_journal.go`، `journalStrict`, `writeJournalStrict`, `loadInputJournal` | JSON فایل، `WebAgent`، relay، filesystem؛ هسته journal مستقل از احراز هویت | ADAPT الگوی intent قبل از write و fail-closed. بازطراحی تراکنشی PostgreSQL در `backend/internal/pkg/dotconnector/journal.go`. هیچ relay یا کد Browser auth منتقل نشده. | `TestJournalPostgres`, `TestTransitionsAndReplay` |
| Agent Tincan همان commit | `internal/history/web_poll.go`، `rateLimitBackoff`, `waitReply`؛ `internal/history/ratelimit_test.go` | context، clock، client.Relay؛ الگوریتم backoff مستقل از احراز هویت | ADAPT الگوریتم نمایی و سقف زمان؛ `retry.go` تنها محاسبه‌ی محلی تاخیر برای خواندن. سقف تلاش و بودجه زمانی، رعایت Retry-After بدون کوتاه کردن، توقف برای interaction/unauthorized. هیچ polling یا تکمیل بر اساس سکون متن. | `TestReadRetryDelay` |
| Beeper `99a7e1d463cb3c085724a76e57cd207b110818c9` | `pkg/connector/backfill.go`، `FetchMessages`, `resumeInterruptedBackfill`, `waitForBackfillAPI` | Matrix/bridgev2، login، API client | REFERENCE کنترل receiver و بازیابی کار، بدون کپی یا import. هیچ backfill عملیاتی پیاده نشده. | EVIDENCE GAP |
| Sub2API+ `18a6583` | `backend/internal/service/chatgpt_browser_agent.go`، `Status`, `Execute`, `ConfirmIdentity`؛ migration 258/259 | نشست تأیید شده، account/profile pin, lease، identity hash | REFERENCE و استفاده مستقیم از جدول binding در `Journal.transaction`. هیچ مسیر یا scope جدید به WSS اضافه نشده. | `TestJournalPostgres` و تست‌های موجود Browser Agent |

## ماتریس ۱۶ قابلیت

PASS فقط برای رفتار داخلی که تست آن اجرا شده است؛ این وضعیت هرگز به معنای اتصال زنده نیست.

| # | الزام | کد / تست | نتیجه و شکاف |
|---|---|---|---|
| 1 | کشف Dot واقعی | هیچ | FAIL — قرارداد کشف مجاز مشخص نیست |
| 2 | تأیید هویت Dot، مالک و اتاق | `Scope`, `transaction`, migration 262؛ binding واقعی DB و fixture مالک آزمون شد | ناقص؛ PASS داخلی binding؛ EVIDENCE GAP برای صحت Dot/room ورودی از transport تأییدشده |
| 3 | ارسال UI | هیچ | FAIL — مسیر جدید اجرا نمی‌شود |
| 4 | ارسال مستقیم مجاز | هیچ | FAIL — API عمومی Dot اثبات نشده؛ مسیر خصوصی پیاده نشده |
| 5 | پاسخ چندبخشی | هیچ | FAIL |
| 6 | تاریخچه و صفحه‌بندی | هیچ | FAIL |
| 7 | ارتباط دوسویه OpenCode | هیچ | FAIL — ابزار و مسیر API جدید ندارد |
| 8 | رویداد و WS | هیچ | FAIL — هیچ اتصال upstream جدید |
| 9 | بازیابی پیام‌های ازدست‌رفته | Journal بازیابی وضعیت intent/unknown در اتصال دوباره DB | ناقص؛ ذخیره حالت PASS، بازیابی feed واقعی FAIL |
| 10 | جلوگیری از پیام/پردازش تکراری | Reserve، lock، کلید یکتا، digest HMAC، Observe؛ race test و PostgreSQL | PASS داخلی؛ EVIDENCE GAP برای اتصال به ارسال واقعی و re-pair |
| 11 | وظیفه طولانی غیرهم‌زمان | State و task_id | ناقص؛ scheduler/worker وجود ندارد |
| 12 | وضعیت واقعی وظیفه | `Observe` نیاز به پیام تأییدشده و reference evidence دارد | ناقص؛ transport اثبات وضعیت ندارد |
| 13 | نتیجه وظیفه | `evidence_ref` داخلی | ناقص؛ دریافت محتوای نتیجه ندارد |
| 14 | فایل و پیوست | هیچ | FAIL |
| 15 | درخواست تأیید با تصمیم صریح | هیچ ابزار تأییدی صادر نشده | FAIL — تأیید خودکار وجود ندارد، UI/contract نیز پیاده نشده |
| 16 | خطا/Timeout/Retry/Backoff/مصرف | `retry.go`، `Unknown`، تست محاسبه | PASS داخلی برای سیاست محاسبه و منع retry ارسال مبهم؛ EVIDENCE GAP برای اجرای hold و log در scheduler واقعی |

## ممیزی داخلی افزایشی

- Producer/Binding: بسته فقط API داخلی Go دارد؛ purposefully هیچ HTTP/MCP endpoint ندارد. Scope باید در آینده از context تأییدشده ساخته شود، نه بدنه درخواست.
- Validator: scope و IDهای محدود، HMAC digest با کلید مستقل، انتقال‌های monotone، عدم انتقال unknown به rejected یا intent، receipt مستقل از state نهایی، عدم تغییر receipt/task پس از تأیید. replay همسان idempotent است. کلید digest از زیرساخت مجاز آینده باید تزریق شود، نه secret مرورگر.
- DB: migration 262 با primary key همه ابعاد scope، composite FK به binding parent، index یکتا برای unresolved room و receipt؛ خواندن/نوشتن قفل binding را می‌گیرد و سپس انقضای lease را دوباره با clock_timestamp بررسی می‌کند. هیچ اطلاعات نشست محرمانه یا متن پیام ذخیره نمی‌شود.
- مثال نقض: ۱۲ درخواست هم‌زمان فقط یک fresh reserve؛ payload عوض‌شده رد؛ room دیگر نتیجه ندارد؛ binding مالک دیگر رد یا scope جدا؛ هویت متفاوت، lease منقضی و revoke رد؛ receipt تکراری به request دیگر rollback؛ restart قبل از ack، همان request unknown برمی‌گردد و ارسال تازه صادر نمی‌شود؛ تکمیل بدون evidence و تغییر task/receipt رد.
- محدودیت: DB به‌تنهایی اتصال زنده یا مالکیت upstream room را نمی‌سنجد؛ rebind/revoke حذف binding به حذف journal منجر می‌شود (در شبکه عملیاتی آینده، reconciliation/re-pair قبل از ارسال باید جداگانه حل شود). هیچ مجوز dispatch از نتیجه Reserve استنباط نشود. بررسی Scheduler readiness و نسل اتصال در نقطه dispatch ضروری است. نگهداری/حذف داده مطابق سیاست عملیاتی آینده و هیچ read retry خودکار در این نسخه انجام نمی‌شود.

## آزمون و دستور اجرا

Go 1.27.5 و PostgreSQL 17.12 روی محیط ابری مستقل استفاده شدند. تست PostgreSQL واقعی صرفاً schema ساختگی و migrationهای 258، 259 و 262 را به کار می‌گیرد. Repo dependencies تغییر نکردند. هیچ حساب کاربر، سرویس upstream یا داده واقعی مورد استفاده قرار نگرفت.

```bash
git fetch origin
git switch docs/dot-connector-auth-research
git pull --ff-only origin docs/dot-connector-auth-research
cd backend
go test -race ./internal/pkg/dotconnector
go vet ./internal/pkg/dotconnector
go build ./internal/pkg/dotconnector
go test ./internal/pkg/chatgptbrowseragent ./internal/pkg/chatgptweb
```

برای آزمون یکپارچه Journal، روی PostgreSQL آزمایشی مستقل یک دیتابیس خالی به نام `dot_connector_test` ایجاد کن. DSN فقط برای همان دیتابیس لوکال باشد؛ اجرای تست با DSN دیگر رد می‌شود. از اکانت/دیتابیس عملیاتی استفاده نشود.

```bash
DOT_JOURNAL_TEST_DSN='postgres://TEST_USER@127.0.0.1:TEST_PORT/dot_connector_test?sslmode=disable' \
  go test -count=1 -race -v ./internal/pkg/dotconnector
```

PASS: آزمون‌های scope، انتقال و replay، backoff و آزمون واقعی PostgreSQL؛ `go vet` و build بسته مستقل؛ تست‌های موجود `chatgptbrowseragent` و `chatgptweb`. Build جامع Sub2API+ و Frontend اجرا نشده‌اند. این دستورها Harness پذیرش زنده Dot نیستند؛ هنوز استفاده از OpenCode برای ارسال مستقیم به Dot قابل تأیید نیست.

**گیت انتشار:** PR7 Draft بماند؛ ادعای تکمیل ۱۶ الزام یا اتصال عملیاتی ممنوع است. transport مجاز، اتصال API/UI/OpenCode، رویداد، فایل، approval و پذیرش زنده هنوز لازم‌اند. هیچ تغییر main یا Merge.
