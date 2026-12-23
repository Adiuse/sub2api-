# Dot Connector — وضعیت توسعه و ممیزی PR7

> آخرین مرجع ممیزی دوسویه ۱۶ الزام: [گزارش نهایی و ماتریس ۵۸ ردیفی](DOT_CONNECTOR_REQUIREMENT_AUDIT_FINAL_FA.md) و [CSV](DOT_CONNECTOR_REQUIREMENT_TRACE.csv). بخش‌های محلی recovery، read admission، approval journal و file/task evidence تکمیل شده‌اند؛ مسیرهای upstream واقعی همچنان غیرفعال هستند.

> آخرین وضعیت توسعه و پذیرش: [بازممیزی و ماتریس PR7](DOT_CONNECTOR_ACCEPTANCE_REAUDIT_FA.md). فقط Browser Agent موجود؛ OAuth/Hermes، MCP سفارشی، احراز هویت موازی و fallback وارد نشده‌اند. تکمیل زندهٔ ۱۶ معیار احراز نشده است.
> به‌روزرسانی دور استاتیک: [بخش ۶ باز‌ممیزی](DOT_CONNECTOR_ACCEPTANCE_REAUDIT_FA.md#۶-دور-تکمیل-استاتیک-مستقل-از-حساب-واقعی)؛ guard پایدار re-pair و ack مصرف‌کننده در لایه داخلی تکمیل و با PostgreSQL 17 آزمایشی اثبات شدند. بخش‌های تاریخی زیر وضعیت همان دورها را گزارش می‌دهند.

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

## دور دوم — لایهٔ هماهنگی، Feed و ابزارهای OpenCode

نسخهٔ مبنا: `215edc64bcf00fe8565c2c45af217a8ab57ead4e`. این بخش وضعیت دور اول را به‌روز می‌کند، نه اینکه محدودیت upstream را رفع‌شده اعلام کند. هیچ حساب واقعی، استخراج اعتبارنامه/توکن، تغییر allowlist مرورگر، fallback، یا Custom MCP OpenAI اضافه نشده است.

### توسعه و آزمون

- `backend/internal/pkg/dotconnector/coordinator.go`: قرارداد BindingResolver، Transport و Ledger، ثبت intent پیش از ارسال، تلاش محلی حداکثر یک‌بار، بررسی مجدد scope و generation، Timeout محدود، حالت UNKNOWN در ارسال مبهم، status محلی مستقل از شبکه، refresh فقط خواندنی، پیوند Task ID بعد از پذیرش پیام، نتیجهٔ نهایی صرفاً با شناسه و شاهد همبسته. Transport concrete هنوز موجود نیست؛ این Coordinator قرارداد اتصال را اعمال می‌کند و جایگزین کنترل هویت اتمیک در لحظهٔ dispatch واقعی نمی‌شود.
- `feed.go`, `checkpoint.go`, migration `263_dot_connector_feed.sql`: قرارداد نرمال‌شدهٔ صفحه‌بندی با cursor انحصاری (نه فرمت خصوصی upstream)، بررسی role/شناسه/room/generation، چندقسمتی بر پایهٔ reply-to صریح، تشخیص gap، ثبت اتمیک cursor و dedup set در PostgreSQL، replay صفحهٔ آخر به صورت idempotent، رد صفحهٔ تغییرکرده و شناسه‌ای که قبلاً ثبت شده، سقف ۱۰٬۰۰۰ شناسه در اتاق و توقف هنگام پرشدن. هیچ متن پیام، URL فایل یا اعتبارنامهٔ مرورگر در DB ذخیره نمی‌شود. این checkpoint برای متادیتا است؛ ارسال خروجی به مصرف‌کننده و ack مصرف‌کننده هنوز پیاده نشده است.
- `handler.go`: HTTP adapter داخلی برای submit/status/refresh؛ guard و resolver تزریقی و الزامی، هیچ auth پیش‌فرضی ندارد؛ کلید JSON تکراری، فیلد غیرمجاز، scope نادرست و بدنهٔ بیش از سقف رد می‌شود. هیچ مسیر عمومی در Sub2API رجیستر نشده تا transport و guard واقعی وجود داشته باشند. پاسخ خطا body و secret upstream را منتقل نمی‌کند.
- `tools/dot-opencode/`: پلاگین OpenCode v2 با SDK واقعی `@opencode/plugin@2.6.7` و lockfile، ابزارهای `sub2api_dot_submit`، `sub2api_dot_status` و `sub2api_dot_refresh`. فقط به Gateway پیکربندی‌شده متصل می‌شود، نه ChatGPT، با عدم follow redirect، Timeout، محدودیت پاسخ و عدم retry خودکار write. بدون محیط پیکربندی ابزارها ثبت نمی‌شوند. این پلاگین برای مدل از endpoint موجود Sub2API استفاده نمی‌کند و مدل جایگزین Dot نیست؛ ابزارها مسیر جدا دارند. [مستندات رسمی OpenCode](https://opencode.ai/docs/build/plugins/server/#tools). اتصال آن به Sub2API زنده هنوز فعال نیست.
- مرجع کد: منطق واقعی Tincan `extension/send.js:run` (علامت clicked قبل از تأیید و منع ارسال مجدد در خطای مبهم) و `internal/history/dots_out.go` (feed window، LastSeenID، gap و dedup) در commit `e71638d20cde9e94a9c77b7dbb35cf83c23499b1` بازخوانی و الگوهای مستقل با قرارداد سخت‌گیرانه، Go و PostgreSQL تطبیق داده شدند. برخلاف heuristic Tincan، scope/receipt/parent صریح لازم است. کد مرورگر/احراز هویت Tincan و Beeper منتقل نشده؛ مکانیزم backfill Beeper همان REFERENCE دور اول است. این کار استخراج کامل ماژول‌های transport منتخب محسوب نمی‌شود.

### ماتریس به‌روز ۱۶ معیار

| # | وضعیت داخلی دور دوم | وضعیت پذیرش واقعی |
|---|---|---|
| 1 کشف | ندارد | FAIL |
| 2 جداسازی هویت | DB binding + resolver و generation contract؛ آزمون scope جعلی | EVIDENCE GAP: resolver واقعی و مالکیت upstream |
| 3 ارسال UI | قرارداد send و خطای مبهم | FAIL: Web UI adapter ساخته نشده |
| 4 ارسال مستقیم | قرارداد send | FAIL: transport مجاز ثابت نشده |
| 5 پاسخ چندبخشی | گروه‌بندی صریح `ReplyParts`، تست پاسخ نامرتبط | EVIDENCE GAP: feed واقعی |
| 6 تاریخچه و صفحه‌بندی | قرارداد و checkpoint اتمیک | EVIDENCE GAP: دریافت صفحات واقعی |
| 7 OpenCode | پلاگین واقعی و Typecheck؛ HTTP مصنوعی | EVIDENCE GAP: mount و اتصال زنده |
| 8 رویداد/WS | ندارد | FAIL |
| 9 Recovery | cursor اتمیک و تشخیص gap و replay پس از reconnect | EVIDENCE GAP: backfill upstream و consumer ack |
| 10 Dedup | Journal و checkpoint، ۱۲ درخواست/صفحهٔ هم‌زمان در PostgreSQL و ۲۴ درخواست در fixture | EVIDENCE GAP: dispatch واقعی و re-pair |
| 11 کار طولانی | status جدا از submit و مشاهدهٔ غیرهم‌زمان، task ID دیرهنگام | EVIDENCE GAP: worker/scheduler واقعی |
| 12 وضعیت | پذیرش و completion تفکیک و صراحت شاهد | EVIDENCE GAP: وضعیت واقعی و adapter |
| 13 نتیجه | Evidence ref و grouping محلی | EVIDENCE GAP: دریافت/تحویل محتوای واقعی |
| 14 فایل | اعتبارسنجی IDهای opaque فقط | FAIL: upload/download |
| 15 Approval | GatewayGuard contract، رد درخواست ناخواسته در fixture | FAIL: UI و تصمیم واقعی owner |
| 16 پایداری | محدودیت، عدم retry write، سیاست read retry دور اول؛ آزمون Timeout و response نامعتبر | EVIDENCE GAP: rate hold پایدار، scheduler و Retry واقعی |

### شواهد اجرای دور دوم

- Go 1.27.5؛ PostgreSQL 17.12 مستقل و TCP loopback؛ migrationهای 258، 259، 262، 263 در schema ساختگی؛ `go test -count=1 -race ./internal/pkg/dotconnector` PASS با DSN محلی، `go vet` و `go build` PASS. آزمون‌ها: lost ack و عدم ارسال مجدد بعد از restart، task ID دیرهنگام، منع completion قبل از پذیرش، generation/room جعلی، gate HTTP، JSON نامعتبر، ۱۲ ingest رقابتی، rollback cursor در شناسه تکراری، replay پس از بازکردن اتصال و تغییر محتوا، جداسازی حساب، Coordinator روی Journal واقعی. سرور آزمایشی متوقف شد.
- Node 24.24.0؛ SDK 2.6.7 واقعی در محیط مستقل: سه تست `npm test` PASS (HTTP loopback، منع ارسال مجدد در قطع پاسخ، پاسخ جعلی، ثبت غیرفعال در نبود پیکربندی و نام ابزارها در context ساختگی). `npm run typecheck` PASS. این تست، اجرای واقعی OpenCode CLI یا ارسال Dot واقعی نیست.
- اجرای جامع backend/frontend و Browser Agent جدید در این دور انجام نشده. هیچ حساب واقعی یا مرورگر حساب کاربر استفاده نشده.

```bash
cd backend
# DSN باید دیتابیس مستقل و خالی dot_connector_test روی loopback باشد:
DOT_JOURNAL_TEST_DSN='postgres://TEST_USER@127.0.0.1:TEST_PORT/dot_connector_test?sslmode=disable' \
  go test -count=1 -race ./internal/pkg/dotconnector
go vet ./internal/pkg/dotconnector
go build ./internal/pkg/dotconnector
cd ../tools/dot-opencode
npm ci --ignore-scripts
npm test
npm run typecheck
```

**گیت انتشار:** PR7 همچنان Draft؛ لایه محلی و کلاینت آزمایش‌شده‌اند، ولی Browser Agent عملیاتی، discovery/send واقعی، feed/event WS، upload/download، approval، mount احرازشده، account-pool/scheduler و پذیرش زنده هنوز ندارند. قید عدم Custom MCP و عدم fallback به معنی نبود مسیر عمومی تاییدشدهٔ فعلی برای این اتصال است. برای رفع این شکاف نیاز به transport مجاز و قرارداد اثبات‌شده است؛ هیچ mock، استفاده از credential خصوصی، گردش حساب برای دورزدن محدودیت و heuristic پاسخ جایگزین آن نمی‌شود. همچنین re-pair و تداوم journal پس از حذف binding، محدودیت نگهداری checkpoint، گیت پایداری نسل اتصال، بودجه rate-limit و ack مصرف‌کننده باید پیش از mount واقعی حل شوند. هیچ Merge یا تغییر main انجام نشده است.

## دور سوم — انتخاب مالک: فقط Browser Agent (بدون تغییر قیود)

مبنا: `d9b23d2cde181a762c3d69936047bc0dcb7f3169`. مسیر رسمی دیگر، MCP سفارشی، OAuth مستقل، fallback یا تغییر طرح احراز هویت وارد نشده است.

### یافته واقعی و اصلاح

در [کد انتخاب‌شده Agent Tincan](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/send.js#L295-L309) شناسهٔ صفحهٔ Dot دو بخش با جداکنندهٔ `~` دارد (تا ۱۲۹ نویسه). قرارداد دور قبل `~` را در Go، PostgreSQL و کلاینت OpenCode رد می‌کرد؛ بنابراین شناسهٔ واقعی حتی به مرحلهٔ transport نمی‌رسید. بستهٔ `dotidentity`، اعتبارسنج مستقل کلید Dot، اصلاح Go/HTTP/OpenCode و migration افزایشی 264 این نقص را برطرف می‌کنند. شناسهٔ Dot با شناسهٔ room یکی نیست؛ از هیچ قطعه‌ای مالکیت یا room استنباط نمی‌شود. آزمون واقعی PostgreSQL روی شناسهٔ ۱۲۹ نویسه‌ای و cursor موفق بود؛ migration 262 درجا تغییر نکرده است.

### اولین مسیر UI واقعی و محدود

- `dot.ui.probe` در Browser Agent: استفاده از **همان** binding، profile و CDP؛ باز کردن یک target موقت، بررسی URL دقیق فقط در دامنهٔ ChatGPT و کنترل composer عمومی؛ مکانیزم UI با selectorهای واقعی Tincan (`extension/send.js:221`) تطبیق داده شد. کنترل ورود، dialog/CAPTCHA، redirect، چند composer، پیش‌نویس موجود و انقضای نشست fail-closed است. هیچ history/text خروجی، Cookie/token، فراخوانی endpoint خصوصی، کلیک Send، یا شناسهٔ roomِ حدس‌زده‌شده ارسال نمی‌شود. در انتها فقط target موقت برای بستن درخواست می‌شود؛ اگر اتصال CDP قطع شود تضمین cleanup ممکن نیست.
- `BrowserAgentService.ProbeDotUI`: از مسیر عادی مدل جداست. مالک بودن مدیر نسبت به pairing، وضعیت active، همان session و lease/مالکیت gateway بررسی می‌شوند؛ WSS موجود دارای scope دقیق به Agent/Account/Profile/Request است. پاسخ محدود و schema مشخص است و `room_verified=false` و `delivery_verified=false` اجباری‌اند. ناسازگاری صفحه Dot به‌خودی‌خود مدل‌های GPT همان حساب را از دسترس خارج نمی‌کند. هیچ account-pool fallback وجود ندارد.
- `POST /api/v1/admin/accounts/:id/browser-agent/dot-ui/probe`: مسیر موجود admin auth/audit/guard، فقط برای شناسهٔ صفحهٔ مشخص و درخواست صریح. Admin UI موجود در Browser Agent Pairing Modal کنترل Probe و وضعیت را نمایش می‌دهد (EN/ZH). این مسیر **ارسال task از OpenCode نیست**.
- فعال‌سازی پیش‌فرض خاموش است. برای آزمون محلی مالک، بعد از Pull و Build همان Browser Agent/Gateway، متغیر `BROWSER_AGENT_DOT_UI_PROBE_ENABLED=1` را در محیط هر دو process تنظیم کند. سپس در پنل همان اکانتِ paired/active، شناسهٔ صفحهٔ Dot خودش را وارد و «Inspect Dot UI» بزند. این probe هیچ پیام واقعی ارسال نمی‌کند. فعال‌کردن این گیت auth/entitlement جدید یا مجوز ارسال خودکار ایجاد نمی‌کند.

### شواهد دور سوم

- Go race test بسته‌های `dotidentity`، `dotconnector` و `chatgptbrowseragent` PASS؛ vet PASS. PostgreSQL 17.12 مستقل: migrations 258/259/262/263/264، dedup و checkpoint قبلی و شناسهٔ ۱۲۹ نویسه‌ای PASS. DB آزمایشی متوقف شد.
- `go test -p 1 -count=1 -run '^TestDotUI' ./internal/service ./internal/handler ./internal/server/routes` PASS (دو تست service و زیرآزمون‌های WSS fixture، بسته‌های handler/routes فقط compile؛ بدون تست مستقیم handler). owner reject، منع مسیر مدل، WSS scope، پاسخ بدون شاهد یا جعلی رد شدند.
- CDP fixture با WebSocket واقعی و پاسخ ساختگی: target موقت، URL صحیح، redirect، cross-origin، dialog/block، فرمان‌های محدود و cleanup آزموده شدند.
- Chromium واقعی با Playwright و صفحهٔ کاملاً مصنوعی و مسدودکردن درخواست‌های خارج fixture: همان JavaScript تولیدشده توسط Go برای composer خالی، پیش‌نویس، چند composer، hidden، dialog، login و mismatch URL PASS. کد آزمون مستقل `tools/dot-ui-fixture/probe.test.mjs`، dependencies فقط fixture. هیچ درخواست واقعی به ChatGPT یا حساب واقعی انجام نشد.
- API frontend و locale completeness: هفت تست Vitest پاس در محیط وابستگی‌های هدفمند؛ compile script/template فایل Vue پاس؛ نصب کامل frontend به‌دلیل فضای محدود و ناسازگاری pnpm اولیه متوقف شد، بنابراین Typecheck/Build جامع frontend ادعا نمی‌شود.
- Node tests کلاینت OpenCode (دو تست HTTP و validator) PASS. ابزارهای قبلی همچنان از مسیر مجاز آینده استفاده می‌کنند و probe را معادل اتصال کامل نشان نمی‌دهند.

```bash
cd backend
# DSN همان دیتابیس آزمایشی مستقل طبق دستور دور اول
DOT_JOURNAL_TEST_DSN='postgres://TEST_USER@127.0.0.1:TEST_PORT/dot_connector_test?sslmode=disable' \
  go test -count=1 -race ./internal/pkg/dotidentity ./internal/pkg/dotconnector ./internal/pkg/chatgptbrowseragent
go test -p 1 -count=1 -run '^TestDotUI' ./internal/service ./internal/handler ./internal/server/routes
cd ../tools/dot-ui-fixture
npm ci --ignore-scripts
node --test probe.test.mjs
```

**گیت واقعی باقی است:** طبق [توضیح صریح خود Tincan](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/send.js#L34-L46)، URL صفحه، thread/room را اثبات نمی‌کند و بعد از click هم تغییر نمی‌کند؛ تأیید تحویل آن از feed خصوصی است. با انتخاب مالک فقط Browser Agent، راه رسمی دیگری وارد نمی‌شود و endpoint غیرمستند یا استخراج خودکار conversation به‌عنوان راه‌حل درج نشده است. در ماتریس: معیار ۲ قالب شناسه و binding اصلاح شده ولی room verification هنوز GAP؛ معیار ۱ مشاهدهٔ صفحهٔ مشخص (نه discovery کامل) و معیار ۳ probe composer (نه ارسال) ناقص‌اند؛ معیارهای دیگر همان وضعیت دور دوم‌اند. ارسال مستقیم، دریافت پاسخ، رویداد و WS upstream، فایل، approval و scheduler هنوز عملیات واقعی نیستند. هیچ حساب واقعی آزمایش نشد، هیچ Merge انجام نشد. PR باید Draft بماند.

## دور چهارم — مسیر واقعی OpenCode → Gateway → Browser Agent (فقط خواندنی)

مبنا: `3e0e613ed977d3056e1591fff04ec1ed4336d916`. طبق انتخاب مالک، هیچ مسیر احراز هویت، endpoint خصوصی upstream، MCP سفارشی OpenAI، fallback به مدل یا حساب دیگر و هیچ تغییر محدودیت انجام نشده است. در این دور مسیرهای واقعی زیر به Gateway افزوده شدند؛ قبلاً ابزارهای OpenCode فقط به قرارداد mount نشده متکی بودند.

- `GET /v1/sub2api/dot/targets`: فقط فهرست مقصدهایی که مالک صریحاً در Gateway مجاز کرده است؛ حساب pinned باید فعال و متعلق به همان مالک باشد. این فهرست «کشف واقعی اتاق‌های Dot» نیست.
- `POST /v1/sub2api/dot/probe`: درخواست محدود به یک `dot_id` canonical؛ از API key auth موجود، pin گروه، مالک فعال، allowlist مستقل در `BROWSER_AGENT_DOT_GATEWAY_GRANTS` و همان binding و WSS استفاده می‌کند. کنترل عضویت گروه، وضعیت فعال، محدودیت زمانی/RateLimit/Overload/hold حساب و عدم shadow با منطق موجود Account انجام می‌شود، نه با انتخاب حساب جایگزین. پاسخ موفق صرفاً مشاهدهٔ composer است؛ room و delivery همیشه false هستند. محدودیت cooldown پیش از dispatch اضافه شد.
- Gateway grants: مقادیر `keyID:adminID:accountID:compoundDotID` (شناسه‌های عددی DB نه credential)، حداکثر ۶۴ رکورد و ۱۶ Dot برای هر key. پیکربندی مبهم/نامعتبر، key خارجی، owner نادرست، گروه یا حساب دیگر رد می‌شود. هیچ credential از مرورگر یا پاسخ upstream خارج نمی‌شود.
- OpenCode با SDK موجود سه ابزار واقعی `connections`، `targets` و `probe` را ثبت می‌کند. برای چند اکانت، انتخاب alias صریح الزامی است؛ هر alias دارای کلید محلی Sub2API مخصوص pin خودش است، نه توکن ChatGPT. شکست یک alias باعث درخواست به alias دیگر نمی‌شود. ابزارهای قبلی submit/status/refresh به‌عنوان قابلیت عملیاتی ثبت نمی‌شوند چون transport واقعی ندارند. آدرس gateway محدود به مسیر نصب‌شده و HTTPS یا loopback است؛ redirect، body نامعتبر و شاهد room/delivery جعلی رد می‌شوند.
- `tools/dot-opencode/smoke.mjs`: اجرای مستقل توسط مالک روی Gateway و حساب pair شدهٔ خودش؛ هیچ ارسال، خواندن تاریخچه، دریافت credential یا تأیید عملیاتی ادعایی انجام نمی‌دهد. راهنمای تنظیم یک یا چند اتصال در [README](../tools/dot-opencode/README.md).

### وضعیت چهار مورد درخواستی

| قابلیت | وضعیت کد این دور | آزمون زنده |
|---|---|---|
| انتخاب حساب و اتصال OpenCode به Gateway و Browser Agent | mount واقعی، auth موجود + pin + محدودیت‌های Account + allowlist صریح؛ چند اتصال مستقل بدون fallback | نیازمند اجرای محلی مالک |
| تشخیص مقصد و ارسال | فهرست مقصدهای مجاز + probe آدرس صفحه و composer؛ URL فقط manual handoff است، room واقعی و ارسال پیاده نشده‌اند | FAIL برای ارسال خودکار |
| پاسخ، تاریخچه، events | قرارداد محلی دور دوم؛ adapter واقعی وجود ندارد | FAIL برای دریافت واقعی |
| فایل، Approval و وضعیت کار واقعی | هیچ endpoint عملیاتی ثبت نشده؛ grant صرفاً مجوز خواندن probe است، نه مجوز ارسال/تأیید | FAIL |

**محدودیت تعیین‌کننده:** در کد upstream انتخاب‌شده (Tincan، همان مرجع دور سوم)، نشانی UI اتاق را مشخص نمی‌کند و کلیک Send نیز نشانی را تغییر نمی‌دهد. بدون قرارداد عمومی قابل مشاهده برای اتاق، شناسه پیام، همبستگی پاسخ و رسید، نمی‌توان ارسال قطعی یا عملیات دوسویه را با Browser Agent و قیود فعلی ثابت کرد. این شکست صرفاً عدم اجرای تست زنده نیست: adapter ارسال و feed واقعی هنوز موجود نیستند. هیچ حالت ساختگی، انتخاب حدسی اتاق یا کلید API مدل به‌عنوان پذیرش آن ثبت نشده است.

### شواهد دور چهارم

- Go 1.27.5 روی کامپیوتر ابری مستقل؛ هر پنج بستهٔ `chatgptbrowseragent`، `service`، `handler`، `server/middleware` و `server/routes` برای آزمون‌های هدفمند زیر PASS. شامل WSS/CDP fixture، owner/pin جعلی، key/role/group/owner/RateLimit/hold نادرست، JSON مبهم، جلوگیری از ارسال در route جدید، cooldown و ثبت واقعی دو route در Gin. این آزمون‌ها upstream ساختگی دارند؛ اجرای حساب واقعی، Build جامع و CI در این دور انجام نشده‌اند.
- پنج آزمون Node کلاینت (شامل HTTP loopback واقعی، جلوگیری از redirect، عدم fallback چند حساب و رد شاهد جعلی) و آزمون ثبت ابزارها با SDK واقعی PASS؛ Typecheck ابزار OpenCode نیز PASS. این مدرک اجرای OpenCode CLI با حساب واقعی نیست.
- اجرای دقیق:
```bash
cd backend
go test -p 1 -count=1 -v -run '^TestDotGateway|^TestDotUI|^TestBrowserAgentRouteScope' ./internal/pkg/chatgptbrowseragent ./internal/service ./internal/handler ./internal/server/middleware ./internal/server/routes
cd ../tools/dot-opencode
npm ci --ignore-scripts
npm test
npm run typecheck
```
- هیچ migration یا تغییری در main لازم نبود؛ Draft PR7 تنها مقصد تغییرات است. ارسال و دریافت واقعی، فایل، Approval و پذیرش عملیاتی همچنان بازند.

## دور پنجم — تشخیص مانع واقعی قرارداد UI

مبنا `fc9dac543437bcb887809946033ac47cf15f424c`. سورس هر دو مرجع منتخب مجدداً بررسی شد. [Tincan README:170](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/README.md#L170) و [جدول selectorها در send.js:217–230](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/send.js#L217-L230) صراحتاً composer و Send را معرفی می‌کنند، اما بدون selector پاسخ و با اتکا به feed برای تأیید. در سورس [Beeper در HEAD منتخب](https://github.com/beeper/chatgpt-dots/tree/99a7e1d463cb3c085724a76e57cd207b110818c9) نیز قرارداد رندرشده‌ای که اتاق و رسید را در UI ثابت کند پیدا نشد. هیچ endpoint یا مکانیزم احراز هویت آن feed وارد پروژه نشد.

- گزینه صریح `include_ui_evidence:true` در همان operation خواندنی `dot.ui.probe` و Gateway قبلی اضافه شد؛ بدون این گزینه رفتار قبلی حفظ می‌شود. هیچ مسیر عمومی جدیدی، کلیک، اجرای JS دلخواه، دسترسی به تاریخچه، Cookie یا دادهٔ خصوصی اضافه نشده است.
- `dot_ui_evidence.go`: با همان صفحه و profile/identity binding، فقط bucketهای ۰، ۱، یا ۲+ از selectorهای ثابت کاندید گردآوری می‌شوند. نوع candidate روی والد composer جدا است (room، conversation، thread)؛ همچنین پیام، نقش، link، log، Send، کنترل فعال Send و ورودی فایل. مقدار شناسه/لینک، متن خارج از بررسی boolean پیش‌نویس و HTML خوانده یا ارسال نمی‌شود؛ وضعیت فعال‌بودن Send فقط به‌صورت bucket و کنترل draft قبلی صرفاً boolean گزارش می‌شود. محیط باید بدون dialog/login/CAPTCHA و دارای یک composer باشد. سه یا چند نمونه یکسان در فاصله حداقل ۱٫۲ ثانیه لازم است (برای کاهش false-negative در رندر اولیه).
- Agent و Gateway و Node client هر سه schema محدود و فیلدهای دقیق را کنترل می‌کنند؛ مقدار غیرمجاز، payload اضافه، پاسخ diagnostic غایب یا ناخواسته و ادعای جعلی room/delivery رد می‌شوند. تشخیص candidate به هیچ عنوان اثبات هویت room یا receipt نیست.
- `smoke.mjs default YOUR_DOT_ID --diagnose`: فقط JSON آمار ثابت بدون شناسه حساب/Dot، URL، محتوای پیام، draft یا secret چاپ می‌کند. مالک می‌تواند قبل و بعد از یک پیام آزمایشی که خودش در رابط عمومی می‌فرستد این دستور را اجرا کند. این دادهٔ حداقلی گام لازم برای تعیین قرارداد واقعی مرحله ارسال/دریافت است. جزئیات [README](../tools/dot-opencode/README.md).

این دور **adapter واقعی ارسال/دریافت، فایل و Approval را کامل نمی‌کند**. دلیل باقی‌ماندن، نبود شاهد UI واقعی برای room/receipt است، نه کمبود یک لایه HTTP جدید. خروجی candidate صفر نیز دلیل قطعی نبود قابلیت نیست. هیچ فرض یا fixture معادل پذیرش عملیاتی گزارش نمی‌شود.

### شواهد دور پنجم

- Go 1.27.5: آزمون قرارداد دقیق diagnostic، رد JSON و دادهٔ خصوصی اضافه، تست WSS واقعی با peer ساختگی برای تغییر sample و انتظار پایدارشدن، cleanup، درخواست و پاسخ diagnostic مجاز، diagnostic غایب/ناخواسته و منع دسترسی owner/Pin غلط. تست‌های هدفمند بسته‌های Agent، service، handler و routes PASS شدند. آزمون‌ها روی دادهٔ مصنوعی هستند، نه حساب واقعی.
- Chromium واقعی با Playwright و صفحات ساختگی (همه درخواست‌های خارجی intercept شدند): دو تست fixture PASS؛ شمارنده‌های composer/room/message/Send، عناصر مخفی/تکراری، dialog و عدم افشای متن/شناسه کنترل شدند.
- Node: هشت تست شامل HTTP loopback، schema diagnostic و اجرای واقعی `smoke.mjs --diagnose` در subprocess با دادهٔ مصنوعی PASS؛ Typecheck OpenCode PASS. خروجی diagnostic فاقد شناسه حساب/Dot، URL، متن و secret است.
- اجرای دقیق:
```bash
cd backend
go test -p 1 -count=1 -v -run '^TestDotUI|^TestDotGateway' ./internal/pkg/chatgptbrowseragent ./internal/service ./internal/handler ./internal/server/routes
cd ../tools/dot-ui-fixture
npm ci --ignore-scripts
node --test probe.test.mjs
cd ../dot-opencode
npm ci --ignore-scripts
npm test
npm run typecheck
```
- Build جامع، حساب Plus واقعی، ارسال/دریافت، تأیید عملیاتی و merge در این دور انجام نشده‌اند.
