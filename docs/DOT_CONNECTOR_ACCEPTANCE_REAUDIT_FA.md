# باز‌ممیزی Dot Connector — PR #7

> آخرین مرجع ممیزی دوسویه ۱۶ الزام: [گزارش نهایی و ماتریس ۵۸ ردیفی](DOT_CONNECTOR_REQUIREMENT_AUDIT_FINAL_FA.md) و [CSV](DOT_CONNECTOR_REQUIREMENT_TRACE.csv). بخش‌های محلی recovery، read admission، approval journal و file/task evidence تکمیل شده‌اند؛ مسیرهای upstream واقعی همچنان غیرفعال هستند.

> آخرین دور مستقل: [ممیزی استاتیک هر ۱۶ الزام](DOT_CONNECTOR_STATIC_AUDIT_16_FA.md)، شامل ۷ دسته اصلاح، آزمون‌های synthetic و تفکیک دقیق بخش‌های محلی از قرارداد واقعی.

**وضعیت: Draft؛ توسعهٔ کامل کانکتور هنوز احراز نشده است.** مبنای این دور `7bf6e655e7a639307e8f5bc947d74f15495b1f32` روی `docs/dot-connector-auth-research`، main برابر `a808bfac65d1466d273262198cb84bf9098a6ad8`. PR4 و PR6 در همین baseline main ادغام شده‌اند. هیچ حساب واقعی یا نشست کاربر برای آزمون به کار نرفته است.

## ۱. مرجع و تصمیم انتقال

دو سند پژوهشی قبلی و کد واقعی هر دو checkout بازخوانی شدند. Tincan HEAD همان `e71638d20cde9e94a9c77b7dbb35cf83c23499b1` است. Beeper HEAD جدید `41aa81b244ff564a7d462b6cd411742ba7489364` نسبت به `99a7e1d463cb3c085724a76e57cd207b110818c9` سه فایل را عوض کرده: `pkg/chatgpt/elicitation.go`، `pkg/connector/confirmations.go` و `pkg/connector/incoming_media.go`. تغییر خلاصهٔ تأیید و رسانه، قرارداد عمومی UI برای room/receipt ایجاد نمی‌کند. بررسی مجوزها علت توقف فنی نیست؛ هیچ auth خارجی یا Relay وارد نشده.

| مبدأ و تابع | وابستگی / تفکیک auth | استفاده و مقصد |
|---|---|---|
| Tincan `extension/ops.js`: dotRecord, dotRoom, dotNotPaused, dotFeed, dotHooks, dots.primary/detail/send | getJSON با auth نشست، feed خصوصی برای تعیین room/مالک/رسید؛ source برای تحلیل | فرمان Probe ثابت در Browser Agent بومی، کنترل composer عمومی از `extension/send.js`؛ transport خصوصی اثبات نشده و منتقل نشده |
| Tincan `extension/send.js`: createSender/run | tab و composer، hook قبل click و بعد آن، وابسته به feed | کنترل توقف، عدم ارسال مجدد مبهم در coordinator؛ selector واقعی composer در dot_ui.go اصلاح شد؛ هنوز send اجرا نمی‌شود |
| Tincan `internal/history/web_journal.go`: journalStrict; `web_poll.go`: waitReply; `dots_out.go`: dotWork/reconcileAsk | journal فایل و relay، dedup و backoff مستقل‌پذیر | الگوی intent، replay و fail-closed در dotconnector؛ تست‌های coordinator/handler؛ عدم import relay |
| Beeper `pkg/chatgpt/client.go`: Discover/Verify/Messages/MessagesBefore/Send | Client.do/doAt و identity verification وابسته به auth مستقل | مرجع معماری scope و pagination؛ هیچ endpoint خصوصی به production اضافه نشده |
| Beeper `pkg/chatgpt/signals.go`: StreamSignals؛ `pkg/connector/client.go`: poll/advanceCursor؛ `backfill.go`: fetchHistoryPage | WebSocket مستقل و Matrix + cursor | `dotconnector/feed.go`, checkpoint.go: قرارداد داخلی؛ adapter و ack مصرف‌کننده ناقص |
| Beeper `pkg/chatgpt/thread.go`, media.go, download.go, elicitation.go: Thread/TaskTurns/Upload/DownloadAttachment/RespondElicitation | نیازمند room، attachment و permission upstream؛ login/credentials مستقل | مرجع مفهومی؛ هیچ mount، download، approval یا task status زنده اضافه نشده؛ تصمیم کاربر لازم است |
| Sub2API main `a808bfa`: PR4/PR6 | WSS/CDP و account pin فعلی، Browser Agent موجود | انتقال قابلیت جدید فقط از همین مسیر؛ اصلاح `remote.go`، `chatgpt_browser_agent.go`، `browser_agent_dot_ui.go`، `dot_gateway_grant.go` و `dot_gateway.go`؛ نه auth موازی، نه fallback |

ارجاعات source و تست‌های قبلی با جزئیات خطی در [سند تفکیک](DOT_BROWSER_AGENT_SOURCE_SEPARATION_FA.md) و [سند توسعه](DOT_CONNECTOR_IMPLEMENTATION_FA.md). **مانع:** Tincan صراحتاً در `extension/send.js` می‌گوید آدرس Dot پس از ارسال تغییر نمی‌کند، نشانه پاسخ در UI برای این adapter وجود ندارد و confirm به feed تکیه دارد. Beeper نیز room و owner را از API داخلی کنترل می‌کند. قرارداد مجاز و زنده‌ای برای این عملیات در Browser Agent فراهم نشده؛ مشاهده composer، حدس از URL یا fixture هرگز اثبات room و رسید نیست. حفظ محدودیت‌های دسترسی، CAPTCHA، تأیید و مصرف الزامی است. بدون آزمون مجاز مالک، ارسال/تاریخچه/فایل/Approval واقعی ادعا یا mount نمی‌شوند.

## ۲. یافته‌های استاتیک و اصلاحات این دور

- UI: composer شفاف (opacity=0)، inert و aria-disabled پیش‌تر قابل دسترسی گزارش می‌شد؛ predicate روی والد اکنون fail-closed است. پایداری diagnostic شامل draft نیز هست؛ فقط bucketها خارج می‌شوند.
- خطا: remote همه خطاهای Dot-specific را قبلاً به «browser operation failed» مسطح می‌کرد؛ کدهای ثابت unavailable, interaction_required, busy, timeout در فیلد Error محدود پروتکل v5 (بدون افزودن ErrorCode ناسازگار) اکنون WSS → Gateway → UI/OpenCode را پوشش می‌دهند. خطای محلی Dot به‌خودی‌خود identity مدل را باطل نمی‌کند؛ خطای واقعی identity همچنان گیت قبلی دارد. معنای اختصاصی این خطاها فقط برای عملیات Dot اعمال می‌شود؛ Gateway قبلی بدون قطع اتصال، خطای عمومی قبلی را می‌بیند. HTTP 429 برای cooldown و rate limit، 504 برای timeout، 409 برای عدم احراز و تعامل. هیچ retry خودکار، خطای خام یا credential ارسال نمی‌شود.
- eligibility: مسیر Admin که قبلاً فقط مالک pairing را کنترل می‌کرد، اکنون حساب فعال و schedulable، مالک و عدم shadow را قبل و بعد عملیات کنترل می‌کند؛ Gateway همچنان pin و عضویت گروه را هم حفظ می‌کند. مسیر فهرست مقصد نیز بعد از Status دوباره eligibility را بررسی می‌کند.
- Journal/Coordinator: replay وضعیت Intent/Unknown قبلاً با HTTP 200 برمی‌گشت؛ اکنون 202 همراه با `delivery_uncertain_do_not_resend` و بدون dispatch دوم. Refresh در شاخه UNKNOWN یا error پیش‌تر بدون بازبینی generation/مالک بازمی‌گشت؛ بازبینی قبل از نتیجه الزامی است، از جمله Status و replay.
- OpenCode: دو متغیر محیط مختلف با مقدار credential یکسان دیگر به‌عنوان دو اتصال مستقل پذیرفته نمی‌شوند؛ خطاها محدود و ثابت‌اند. `--audit` صریحاً تمام ۱۶ معیار را گزارش می‌کند؛ ۰ موفقیت زندهٔ ساختگی.
- لاگ: `audit.dot_connector` در Gateway از sink موجود Ops (component شامل audit) عبور می‌کند؛ stage، code، زمان و شناسهٔ WSS تولیدشده ثبت می‌شود. در Browser Agent `dot_ui_probe_finished` فقط correlation با UUID معتبر، account عددی و کد ثابت. نه متن، نه URL، نه توکن/کوکی. فعال بودن و پایداری sink در deployment مالک هنوز نیازمند آزمون است.

## ۳. ماتریس الزام ↔ زنجیره ↔ تست ↔ نتیجه

PASS محدود به آزمون داخلی است. ستون نتیجه پذیرش کامل API/UI واقعی را نشان می‌دهد. EVIDENCE GAP در ردیف دارای زیرساخت، به معنی پذیرش نهایی نیست؛ FAIL برای مسیر اجرایی غایب.

| # | الزام / معیار پذیرش | Producer / API / Binding / Validator | DB / Transport / Integration / Test | نتیجه واقعی |
|---|---|---|---|---|
| 1 | کشف واقعی Dot | targets / ResolveDotGatewayGrant فقط allowlist | بدون upstream discovery؛ TestDotGatewayGrant | FAIL |
| 2 | مالک، Dot و room تأییدشده | Admin/ProbePinnedDotUI → CheckDot*Account → Status → ProbeDotUI | WSS/CDP و scope + identity قبلی؛ TestDotUIOnlyOwnerOperation, TestDotUIProbeUsesPinnedSession؛ room/owner upstream مستقل تأیید نشده | EVIDENCE GAP |
| 3 | ارسال UI و رسید | composer probe؛ بدون click | Tincan hooks نیازمند room و feed؛ Chromium synthetic فقط probe | FAIL |
| 4 | ارسال مستقیم مجاز | LocalHandler dormant؛ قرارداد upstream تأیید نشده | بدون WSS operation عملیاتی send | FAIL |
| 5 | multipart reply | ReplyParts بر reply-to صریح | FeedPage/test؛ adapter واقعی ندارد | FAIL |
| 6 | صفحه‌بندی history | ValidatePage/Checkpoint/Ingest | migration 263/264، dedup داخلی؛ feed واقعی غایب | FAIL |
| 7 | OpenCode دوسویه | index.ts / aliases / targets/probe | SDK و loopback fixture؛ submit/status/events عملیاتی نیستند | FAIL |
| 8 | WS upstream و رویداد غیرهم‌زمان | WSS موجود فقط درخواست Browser Agent | subscription upstream ندارد | FAIL |
| 9 | بازیابی از قطعی | checkpoint داخلی | cursor اتمیک؛ ack مصرف‌کننده و feed واقعی ندارد | FAIL |
| 10 | dedup | Coordinator.Submit / LocalHandler guard → Reserve | unique scope/receipt؛ TestCoordinatorRecoveryAndLateTask, TestLocalHTTPUncertainReplay؛ re-pair cascade و adapter باقی | EVIDENCE GAP |
| 11 | task طولانی | intent/accepted/unknown داخلی | scheduler task و dispatch زنده ندارد | FAIL |
| 12 | وضعیت task واقعی | Coordinator.Status/Refresh داخلی | TestCoordinatorUnknownAfterRevocation؛ operation واقعی ندارد | FAIL |
| 13 | نتایج task | EvidenceRef داخلی | بدون دریافت نتیجه upstream | FAIL |
| 14 | فایل | فقط candidate file input در probe | هیچ upload/download Dot واقعی؛ BrowserAgent model-specific file جایگزین نیست | FAIL |
| 15 | approval با تصمیم انسانی | بدون UI/route عملیاتی | نه auto-approval، نه آزمون واقعی | FAIL |
| 16 | خطا/مهلت/مصرف | ProbePinnedDotUI/ProbeBrowserAgentDotUI → WSS → CDP | TestDotUIWireErrorClassification, TestDotGatewayProbeError, TestDotGatewayAccountEligibility, Node error test، لاگ audit؛ مسیرهای send/events هنوز نیستند | EVIDENCE GAP |

ماتریس API موجود و regression بررسی شد؛ این گزارش **یک دور ممیزی کامل بدون یافته جدید برای کل ۱۶ معیار نیست**. موارد فاقد adapter هنوز FAIL هستند و نمی‌توان آنها را با tests synthetic به PASS تبدیل کرد. آزمون واقعی owner برای اثبات room/receipt و بقیه قابلیت‌ها لازم و به تنهایی کافی نیست؛ باید adapter واقعی و مجاز هم وجود داشته باشد.

## ۴. اجرای محلی مالک (بدون ارسال)

```bash
git fetch origin
git switch docs/dot-connector-auth-research
git pull --ff-only origin docs/dot-connector-auth-research
cd backend
go test -p 1 -count=1 -run '^TestDotUI|^TestDotGateway|^TestBrowserAgentRouteScope' ./internal/pkg/chatgptbrowseragent ./internal/service ./internal/handler ./internal/server/routes
go test ./internal/pkg/dotidentity ./internal/pkg/dotconnector
cd ../tools/dot-opencode
npm ci --ignore-scripts
npm test
npm run typecheck
```

برای Build/Deployment از دستورهای موجود [Browser Agent](PR4_CHATGPT_BROWSER_AGENT_CONTINUATION.md) و [OpenCode](OPENCODE_BROWSER_AGENT_ACCEPTANCE.md) استفاده شود؛ Gateway و Browser Agent باید با یک HEAD جدید ساخته شوند، تا تشخیص دقیق خطاها فعال باشد؛ قالب WSS v5 تغییر نکرده و Gateway قدیمی خطای عمومی قبلی را خواهد گرفت. در هر دو process opt-in `BROWSER_AGENT_DOT_UI_PROBE_ENABLED=1` و grant اختصاصی مطابق [راهنما](../tools/dot-opencode/README.md) لازم است.

```bash
# در tools/dot-opencode؛ محیط Gateway/کلید محلی مطابق README
node smoke.mjs default YOUR_DOT_ID --diagnose
# خروجی فاقد ID، URL و متن؛ ۱۶ وضعیت را بدون ادعای عملکرد واقعی گزارش می‌کند.
node smoke.mjs default YOUR_DOT_ID --audit
# کد خروج 3 یعنی پذیرش کامل در دسترس نیست؛ خطای اجرای probe کد 1 است.
```

آزمون زنده را خود مالک با حسابی که مجاز کرده اجرا می‌کند، نه Dot ابری. فایل diagnostic قبل/بعد یک پیام آزمایشی دستی، فقط در صورت تمایل مالک. لاگ Gateway در Ops/System Logs با component `audit.dot_connector` و Browser Agent در stdout با پیام `dot_ui_probe_finished`، برحسب request_id. هیچ آزمایشی در این دور با داده یا حساب واقعی اجرا نشده است.

## ۵. نتایج اجرا در این دور

- Go 1.27.5: آزمون کامل سه بستهٔ `dotidentity`، `dotconnector`، `chatgptbrowseragent` PASS؛ آزمون race دو بستهٔ journal/identity PASS (PostgreSQL زنده به علت DSN آزمایشی غایب اجرا نشد).
- Go آزمون هدفمند `^TestDotUI|^TestDotGateway|^TestBrowserAgentRouteScope|^TestOpsSystemLogSink_ShouldIndex` در چهار بسته Agent/service/handler/routes PASS. اولین اجرای موازی compiler به دلیل محدودیت حافظه kill شد و اجرای ناسازگار همزمان با ویرایش سورس معتبر محسوب نشد؛ نتیجهٔ نهایی بعد از تثبیت سورس با `-p 1` ملاک است.
- OpenCode Node: ۹ آزمون PASS (SDK واقعی و loopback، تایپ قرارداد، خطاهای ثابت، audit CLI و عدم fallback)؛ Typecheck PASS.
- Chromium: ۲ آزمون مستقل روی expression واقعی تولیدشده توسط Go و page fixture PASS، شامل composer نامرئی/inert/disabled و عدم نشت محتوا. درخواست‌های خارج fixture مسدود شدند.
- بررسی استاتیک دوباره و `git diff --check` موفق؛ Build جامع، Frontend کامل، دیتابیس واقعی، upstream/حساب Plus و OpenCode CLI زنده اجرا نشده‌اند. هیچ تست fixture معادل پذیرش Dot واقعی نیست.

## ۶. دور تکمیل استاتیک مستقل از حساب واقعی

مبنای دور: `32751969250f574b869c5fb5869988b9ea44c66b`. به درخواست مالک، نخست تمام نقص‌های قابل بازتولید در لایهٔ داخلی بررسی شدند؛ نه اجرای حساب واقعی، نه استفاده از endpoint خصوصی و نه تغییر روش احراز هویت.

### یافته‌ها و اصلاحات قابل بازتولید

| یافته | مثال نقض / علت | اصلاح و شاهد |
|---|---|---|
| حذف journal در re-pair | `BrowserAgentService.Revoke` ردیف agent را حذف می‌کند؛ FK آبشاری journal را حذف می‌کرد و request قبلی دوباره قابل Reserve بود | migration 265 و تریگر تراکنشی guard: کلید پایدار account/Dot/room/request، hold حالت مبهم و receipt یکتا حتی بعد از re-pair. بدون متن، hash محتوا، فایل یا credential. حذف حساب، guard را نیز حذف می‌کند. خواندن نتیجهٔ agent قبلی از scope جدید ممنوع است. `TestJournalPostgres` آزمون re-pair واقعی DB، receipt قبلی، hold قدیمی، اتاق مستقل، rollback، backfill 264 و حذف حساب |
| جلو افتادن checkpoint از تحویل | cursor قبلاً با Ingest جلو می‌رفت، حتی اگر مصرف‌کننده پیام را نگرفته بود | migration 266، `PreparePage` و `AcknowledgePage`: ثبت HMAC صفحهٔ pending بدون متن، رد صفحهٔ تغییرکرده/شناسه تکراری، cursor و seen فقط بعد از ack پایدار همبسته به همان scope/generation/digest. تکرار دقیق pending قابل بازیابی پس از reconnect؛ صفحهٔ قبلاً commit‌شده redeliver نمی‌شود. `Coordinator.DeliverPage` و `FeedConsumer` قرارداد داخلی هستند. `TestDeliveryOnlyAfterDurableCorrelatedAck` و `TestJournalPostgres` |
| حذف مجوز در فاصلهٔ ثبت نهایی | post-commit recheck وجود نداشت؛ نتیجهٔ قدیمی می‌توانست پس از rebind/revoke به caller بازگردد | `coordinator.go`: بازبینی بعد از Observe در Submit/Refresh، خروجی Submit مبهم و بدون receipt/task قبلی، Refresh رد scope. `TestCoordinatorRevocationAtCommit` |
| قبول receipt نامعتبر در کلاینت محلی | regex JS می‌توانست newline پایانی را قبول کند؛ ۲۰۰ unknown در Submit یا ۲۰۲ accepted و evidence غیرنهایی پذیرفته می‌شد | `client.mjs`: ID دقیق، محدودیت int64، رابطهٔ state/message/task/evidence و کد HTTP؛ عدم retry. تست `job response cannot turn uncertain or uncorrelated metadata into a receipt` |

### قرارداد بازیابی و حریم داده

- `PreparePage` و `AcknowledgePage` در همان lock و scope جدول native binding انجام می‌شوند. فقط HMAC دقیق، متادیتای cursor و شناسه‌ها ذخیره می‌شوند. digest سازگار با checkpoint قبلی v1 است؛ generation جداگانه بررسی می‌شود.
- گارانتی مصرف‌کننده: تحویل حداقل یک‌بار در صورت crash پیش از ack، به شرط feed قابل تکرار و مصرف‌کنندهٔ idempotent (scope + digest و item ID). **Exactly-once** برای سرویس خارجی ادعا نمی‌شود؛ ack معتبر تنها از مصرف‌کنندهٔ مورد اعتماد، نه ورودی مدل یا JSON عمومی.
- tombstone های dispatch حاوی شناسه‌های غیرمحتوایی و پرچم unresolved هستند. برای re-pair، request ID یا receipt قبلی پذیرفته نمی‌شود و hold نامعلوم به‌صورت خودکار منقضی یا حذف نمی‌شود. به محض حذف واقعی account، FK دادهٔ guard را حذف می‌کند. اگر دادهٔ قبلی متناقض باشد، migration fail-closed است؛ پاکسازی خودکار یا force resend تعریف نشده. رفع hold قدیمی بدون شاهد مجاز همچنان نیازمند فرآیند تطبیق مالک است.
- guard و checkpoint تنها زیرساخت داخلی هستند. هیچ مسیر عمومی submit، history، فایل یا approval جدیدی mount نشده و هیچ schema خصوصی upstream حدس زده نشده است.

### تعیین بخش‌های استاتیک و وابسته به قرارداد زنده در هر ۱۶ معیار

| # | بخش تکمیل/تقویت شدهٔ مستقل | بخش باقی‌مانده که به مسیر واقعی وابسته است |
|---|---|---|
|۱| اعتبارسنجی ID و allowlist مالک، targets | discovery حقیقی از upstream |
|۲| scope، pin، eligibility، lease و کنترل generation در DB/HTTP/WSS | احراز مالک، Dot و room واقعی |
|۳| probe composer و جلوگیری از draft/interaction unsafe | Send و receipt معتبر؛ بدون حدس room نمی‌توان Send را فعال کرد |
|۴| قرارداد send، intent قبل از write، guard re-pair و عدم retry مبهم | transport مستقیم مجاز و guard مالک در مسیر dispatch واقعی |
|۵| گروه‌بندی چند بخش بر پایه reply-to صریح | استخراج شناسه/parent واقعی و تحویل |
|۶| validation صفحه و checkpoint دو مرحله‌ای، digest و dedup | صفحه‌بندی واقعی feed |
|۷| سه ابزار خواندنی ثبت‌شده، client contract کارها و validation | ابزارهای عملیاتی submit/history/events/result بعد از transport/guard |
|۸| WSS بومی با scope محدود برای probe؛ قرارداد FeedConsumer | قرارداد رویداد upstream، subscription و مصرف‌کننده عملیاتی |
|۹| pending durable و ack، replay، رد gap و صفحه تغییرکرده | backfill قابل تکرار واقعی؛ اثبات idempotency مصرف‌کننده خارجی |
|۱۰| reserve اتمیک، guard مستقل از agent، rejection receipt تکراری، re-pair tested | اتصال gate به dispatch واقعی و reconciliation مجاز hold |
|۱۱| submit/status/refresh مجزا، timeout و task ID دیرهنگام | اجرای طولانی واقعی و scheduler/worker مبتنی بر منبع معتبر |
|۱۲| state monotone و recheck بعد از commit، عدم extrapolate | وضعیت واقعی upstream و شواهد terminal |
|۱۳| evidence ref و reply grouping/ack | محتوای نتیجه واقعی و مجوز تحویل |
|۱۴| شناسه opaque معتبر و محدود، بدون URL فایل | API/نوع فایل/عمر URL/مالکیت واقعی؛ upload/download پیش از این قرارداد طراحی حدسی نمی‌شود |
|۱۵| guard تزریقی و deny در نبود اجازه، عدم auto-approval | شناسه درخواست تأیید، نمایش تصمیم واقعی مالک و receipt؛ هیچ endpoint تصمیم ساختگی |
|۱۶| خطای ثابت، timeout/cooldown، سیاست retry محدود، هدایت خطا امن | اجرای hold و retry رویدادهای واقعی، پذیرش end-to-end |

**نتیجهٔ پذیرش واقعی تغییر نکرد:** ۱۳ FAIL، ۳ EVIDENCE GAP، ۰ live PASS. آزمون داخلی PostgreSQL این دور پاس شده اما نمی‌تواند وضعیت منبع ChatGPT را اثبات کند. همهٔ عملیات وابسته به قرارداد زنده، تا احراز آن مسدود می‌مانند. این ماتریس بخش‌های مستقل موجود را از کار نیازمند مشاهدهٔ واقعی تفکیک می‌کند؛ ادعای تکمیل نهایی همهٔ ۱۶ قابلیت نیست.

### نتایج آزمون بدون حساب واقعی

- PostgreSQL 17.12 واقعی در schema ساختگی روی TCP loopback، migrationهای 258/259/262/263/264 سپس upgrade 265/266 با journal و checkpoint قدیمی. `TestJournalPostgres` PASS: ۱۲ reserve و ۱۲ page رقابتی، restart، cross-account/room، lost ack، stale generation، re-pair، guard، duplicate receipt و account cascade. PostgreSQL آزمایشی فقط در مدت اجرای تست فعال بود.
- Go 1.27.5: آزمون همهٔ بسته‌های dotidentity، dotconnector، chatgptbrowseragent PASS؛ Race با DSN محلی برای dotidentity و dotconnector PASS؛ تست هدفمند چهاربستهٔ Agent/service/handler/routes PASS. همهٔ داده‌ها synthetic.
- Node: ۱۰/۱۰ PASS، Typecheck PASS؛ اجرای واقعی OpenCode CLI، ChatGPT، frontend/build جامع و deployment حساب کاربر انجام نشد.
- هیچ تغییری در main، PR دیگر، حساب واقعی، limits یا احراز هویت ایجاد نشده؛ PR7 Draft می‌ماند.
- `go vet ./internal/pkg/dotconnector` PASS؛ Build باینری Linux `./cmd/chatgpt-browser-agent` با Go 1.27.5 PASS. باینری اجرا یا به حساب متصل نشد.
