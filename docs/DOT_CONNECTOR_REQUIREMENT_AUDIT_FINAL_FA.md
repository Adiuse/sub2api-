# ممیزی دوسویه، مستقل و الزام‌به‌الزام Dot Connector

**مبنا:** 4d315c692fea1fdcf952626aa928e040b295a67e در Draft PR #7؛ main مبنا a808bfac65d1466d273262198cb84bf9098a6ad8. سند ۲۱۲ خطی اصلی مالک، Pasted text(20261223-073728).txt، و دو سند تحقیقاتی PR7 مجدداً خوانده شدند. معیارهای اصلی دقیقاً بندهای ۱ تا ۱۶ بخش ۳، خطوط ۵۰–۶۵ سند مالک هستند. قیود افقی §§2,4–10 نیز کنترل شدند؛ نتایج قبلی به‌عنوان PASS پیش‌فرض استفاده نشدند.

**[ماتریس قابل پردازش ۵۸ ردیفی الزام ↔ کد ↔ تست ↔ نتیجه](DOT_CONNECTOR_REQUIREMENT_TRACE.csv)** (UTF-8 BOM). ستون‌ها: شناسهٔ زیرالزام، خط منبع، معیار پذیرش، Producer/UI، API/Binding، Validator، Auth/Account Isolation، DB/Constraints، Browser Transport، Integration/OpenCode، Test/Evidence، مثال نقض، وضعیت و وابستگی به آزمون مالک. مسیرها و شماره خطوط با جستجوی دقیق نام توابع در فایل‌های نهایی تهیه شده‌اند. مسیر absent صریحاً NOT IMPLEMENTED / NOT MOUNTED گزارش شده است؛ PASS به criterion همان ردیف محدود است.

## ۱. نتیجهٔ تک‌تک الزامات اصلی

| الزام منبع | کار مستقل از قرارداد upstream که آزموده شد (ردیف CSV) | وضعیت پذیرش کل الزام و مانع دقیق |
|---|---|---|
| R01 کشف Dot واقعی | A–B PASS: allowlist صریح حساب، key/pin و alias؛ عدم ادعای discovery | **FAIL** C: کشف واقعی و فهرست owner/room غایب؛ ابتدا احراز قرارداد |
| R02 هویت Dot/مالک/room | A–B PASS: native account/profile/identity/lease/group، شناسه canonical و recheck | **EVIDENCE GAP** C: مالکیت room واقعی احراز نشده؛ room_verified=false |
| R03 ارسال UI | A–B PASS: composer/draft/dialog/cleanup، cancel و UI epoch؛ بدون click | **FAIL** C: Send و receipt معتبر adapter اجرایی ندارند |
| R04 ارسال مستقیم مجاز | A–B PASS: guard داخلی، intent، admission، receipt، no blind retry | **FAIL** C: native operation و guard واقعی نوشتن mount نشده |
| R05 multipart reply | A–B PASS: parent صریح، scope/gap، pending و durable ack | **FAIL** C: استخراج parent/part و تحویل Live OpenCode |
| R06 تاریخچه/صفحه‌بندی | A–B PASS: reader orchestration، checkpoint، pending/ack/restart | **FAIL** C: fetch history واقعی با قرارداد پیوستگی احراز نشده |
| R07 OpenCode دوسویه | A–B PASS: ۳ ابزار خواندنی، client داخلی submit/status/refresh و validation | **FAIL** C: ابزارهای واقعی submit/event/result/file/approval نصب نشده |
| R08 async WS/events | A–B PASS: native WSS probe و normalized signal فقط برای resync | **FAIL** C: subscription و schema رویداد upstream، نه WSS بومی |
| R09 recovery | A–B PASS: backfill حددار، cursor DB، lost ack/restart و durable hold | **FAIL** C: feed قابل‌تکرار واقعی/مصرف‌کننده خارجی |
| R10 dedup | A–B PASS: reserve/unique receipt/approval guard حتی re-pair و آشتی Read-only | **EVIDENCE GAP** C: شناسه و رسید واقعی برای اثبات dedup end-to-end |
| R11 وظایف طولانی | A–B PASS: accepted/unknown/status/refresh جدا، lease و task ID دیرهنگام | **FAIL** C: task dispatch/scheduler/worker واقعی پس از احراز lifecycle |
| R12 وضعیت واقعی task | A PASS: transition monotone، task/message/evidence و recheck | **FAIL** B: Observe upstream واقعی و علائم معتبر terminal |
| R13 نتایج task | A PASS: ReadTaskResult با تطبیق completed journal، task/evidence/parent و حد داده | **FAIL** B: reader واقعی محتوای result و ابزار عملیاتی |
| R14 فایل | A–B PASS: reuse native MediaManifest، MIME/digest/name/scope، دریافت محلی bounded و عدم افشای جزئی | **FAIL** C: upload/download واقعی و receipt/ownership/type/limit provider |
| R15 Approval | A–B PASS: owner صریح exact revision/choice/expiry، journal یک‌بارمصرف و تطبیق read-only | **FAIL** C: trusted authorizer واقعی و نمایش درخواست/تصمیم/receipt upstream هنوز mount نشده |
| R16 خطا/مهلت/Retry/Backoff/مصرف | A–C PASS: خطاهای ثابت، admission مشترک پایدار، deadline/cancel، لاگ سانسور داده، Retry-After/re-pair | **EVIDENCE GAP** D: policy/پاسخ واقعی upstream و پذیرش operational |

**جمع‌بندی ۱۶ الزام:** ۱۳ FAIL، ۳ EVIDENCE GAP برای پذیرش واقعی. **۴۱ PASS، ۱۴ FAIL و ۳ EVIDENCE GAP** در ۵۸ ردیف معیار محلی/عملیاتی/افقی CSV. FAIL جداگانهٔ چهاردهُم harness جامع زنده (X07.B) است. هر FAIL وابسته به قرارداد مالک دارای ستون owner_runtime_dependency است. این وابستگی به معنی «فقط تست باقی مانده» نیست؛ در موارد مشخص، پس از شواهد مالک لازم است adapter و route/UI واقعی نیز ساخته شوند. درصد ساختگی ۱۰۰ برای قابلیت‌های mount‌نشده اعلام نمی‌شود.

## ۲. راند اول: مثال‌های نقض و اصلاح ریشه‌ای مستقل از حساب واقعی

| ID | ردیف‌ها | نقص قبل / اصلاح | شاهد پس از اصلاح |
|---|---|---|---|
| F01 | R06/R08/R09 | فقط Prepare/Ack برای صفحه‌ای که بیرون فراهم می‌شد، نه orchestration خواندن؛ RecoverFeed از checkpoint جاری، lease حساب، خواندن صفحه، validate cursor/scope/generation، durable ack، بودجه حداکثر ۱۰۰ صفحه و ۲ دقیقه و نتیجه More استفاده می‌کند. HandleFeedSignal فقط محرک sync همان binding است. | PG: دو صفحه، budget یک صفحه، قطع قبل ack، reopen DB و resume صحیح؛ wrong scope/gap/rebound signal unit tests |
| F02 | R03/R04/R09/R11/R12/R16 | backoff helper بدون hold مشترک؛ migration 268 و ReadAdmission lease اتمیک ۴۵ ثانیه و Retry-After پایدار per-account، بدون fallback. Submit/Refresh/Recover/TaskResult/Attachment/Approval gate دارند؛ probe نیز read hold را کنترل می‌کند. | PG: room جدید و re-pair hold را از بین نمی‌برد و Retry-After یک ساعت کوتاه نمی‌شود؛ lease قدیمی رد؛ no-dispatch under hold |
| F03 | R15/R10/R16 | فقط interface عمومی Guard، بدون approval ledger؛ ApprovalCoordinator، Authorizer مورد اعتماد، fresh request و revision/choice/expiry exact، migration 269، intent قبل یک تلاش و reconciliation صرفاً read-only. هیچ auto-approval یا route عمومی ایجاد نشد. | PG: implicit deny، changed definition، replay، conflict، lost acknowledgement و restart، receipt جعلی، read-only reconciliation/re-pair |
| F04 | R14 | فقط ID ضمیمه؛ AttachmentDescriptor و ValidateAttachmentContent با استفادهٔ مستقیم از native MediaManifest.Stream، محدودیت محافظه‌کارانهٔ بومی ۸ MiB، نام بی‌مسیر، digest/MIME، ReceiveAttachment bounded و scope/lease recheck قبل و بعد I/O. هیچ URL دانلود یا فایل اجرایی دلخواه وجود ندارد. | MIME/digest mismatch، traversal، oversize، wrong room قبل I/O، revoke قبل خروج داده رد |
| F05 | R13/R11/R12 | فقط evidence_ref؛ ReadTaskResult نتیجه را به terminal Completed journal، request/message/task/evidence_ref ثابت، parent صریح و bounded parts وصل می‌کند. | unit: قبل terminal هیچ خواندن؛ task/parent جعلی و unrelated reply رد |
| F06 | R16/X06 | لاگ ساختاریافته برای مسیرهای جدید داخلی نداشت؛ startAudit با component قابل index، outcome ثابت، حساب/زمان و reference keyed برای request/receipt، بدون raw error/body/token. | TestAuditNeverReturnsRawReferenceOrError، Ops sink و Gateway test |
| F07 | R07/R16 | job client در خواندن 429/504 generic unavailable بود؛ تفکیک 429/504 read، عدم تغییر ممنوعیت resend write و عدم نمایش raw body. | Node explicit rate-limit/timeout/unknown test؛ Gateway mapping جدید |

## ۳. راند دوم و سوم: مثال نقض خود اصلاحات

1. **Lease منقضی بین Acquire و dispatch:** CheckReadPermit با token exact و زمان کافی پیش از عملیات شبکه و ack؛ PG: expired/replaced permit و old finish رد.
2. **Signal که بین check و Recover دوباره bind می‌شود:** Recover خصوصی expected binding می‌گیرد و اختلاف generation قبل I/O رد می‌شود؛ TestFeedSignalCannotBeReboundBeforeRecovery.
3. **Hold write failure بعد از ارسال معتبر:** caller دیگر receipt موفق نمی‌گیرد؛ رکورد durable قابل استعلام است و پاسخ Unknown/ErrUncertain، بدون resend. TestCoordinatorDoesNotClaimSuccessIfAdmissionPersistenceFails.
4. **Approval DB direct forged scope/downgrade/digest mutation:** tombstone باید پس از حذف agent باقی بماند، پس migration 269 به‌جای FK agent، native row lock و بررسی lease با clock_timestamp بعد از lock، scope/digest immutable و transition monotone می‌دهد. SQL direct برای جعل مالک یا downgrade/digest رد شد. انتخاب غلط هنگام reconcile هم رد شد.
5. **Retry-After در خطای غیرقابل retry:** مقدار صریح به بالا گرد و hold محافظه‌کارانه ذخیره می‌شود؛ Unauthorized/Interaction/Schema خودکار retry نمی‌شوند.

**راند نهایی:** Producer/Binding/Validator/DB/Transport/Acceptance را پس از این اصلاح‌ها با ماتریس و ردیابی معکوس پایین بازخوانی کردم. تست‌های بازتولید جدید، native Browser Agent، API key/pin و route registration، actual OpenCode SDK fixture، UI و PostgreSQL مستقل اجرا مجدد شدند. در دامنهٔ همین قراردادهای محلی آزموده‌شده، نمونهٔ نقض جدیدی در راند نهایی بازتولید نشد. موارد live که producer/binding/transport واقعی ندارند همچنان FAIL یا EVIDENCE GAP هستند؛ absence را به دلیل fixture موفق اعلام نمی‌کنیم.

## ۴. ردیابی معکوس: از کد اجرایی تا الزام

| ورود/ماژول مشخص در درخت واقعی | ردیف‌ها | نتیجهٔ معکوس |
|---|---|---|
| backend/internal/server/routes/gateway.go:237–238 و admin.go:379 | R01/R02/R03/R07/R08/R16 | تمام مسیرهای mount شده Dot فقط targets/probe و Admin probe هستند. هیچ مسیر عمومی write/history/file/approval یافت نشد. |
| api_key_auth.go:browserAgentRouteAllowed، dot_gateway_grant.go، browser_agent_dot_ui.go | R01/R02/R03/R07/R08/R16/X02/X04 | همان pin/owner/group و eligibility، no fallback؛ rate hold مشترک جدید در این مسیر read-only enforce می‌شود |
| chatgptbrowseragent/operations.go:Execute، contract.go، remote.go، dot_ui.go | R02/R03/R08/R16 | تنها OperationID جدید dot.ui.probe، WSS بومی v5؛ هیچ generic URL/credential/export یا کلید room حدسی |
| dotconnector/handler.go/coordinator.go و migrations 262/265 | R04/R10–R12/R07.B/R16.B | typed local HTTP contract unmounted؛ Send/Observe باید بعد از احراز قرارداد واقعی inject شوند |
| feed.go/checkpoint.go/delivery.go/recovery.go و migrations 263/266 | R05–06/R08–09/R10 | normalization، explicit parent، cursor، pending+ack، reader حددار و scoped signal؛ بدون parser خصوصی یا subscription جدید |
| retry.go/read_hold.go/probe_hold.go و migrations 267/268 | R03.B/R04.B/R09.B/R11.B/R16.A/B | account-level hold، current token، time budget و re-pair-safe؛ external adapter باید native account eligibility را نیز رعایت کند |
| task_result.go | R13.A/R11/R12 | only completed journal result، exact scope/task/parent، bounded result؛ TaskResultReader real adapter absent |
| attachment.go و native media_contract.go | R14.A/B | reuse native MIME/digest/size؛ no URL، file execution، path write یا upstream file transport |
| approval.go/approval_journal.go و migration 269 | R15.A/B/R10.B/R16 | trusted explicit owner choice و revision/expiry/receipt، durable guard؛ هیچ endpoint خودکار تأیید ایجاد نشده |
| audit.go و Gateway/Agent log paths | R16.C/X06 | fixed operation/outcome, keyed refs, account, duration؛ بدون داده خام. دیدن لاگ‌ها در deployment مالک جداگانه باید تأیید شود |
| tools/dot-opencode/index.ts + client/smoke | R01/R07/X07 | ثبت دقیق connections, targets, probe؛ submit/status/refresh داخلی unmounted. --audit هر ۱۶ ردیف را گزارش می‌دهد، هیچ live PASS ساختگی ندارد |
| Admin Vue modal + dotProbeState | R02/R03 | UI evidence صریحاً unverified؛ replay/epoch/feature disabled؛ تست actual component در CSV |
| migrations 262–269 و همهٔ تست‌های جدید | R02/R04–06/R09–16 | DB و acceptance witnesses در هر ردیف CSV با شماره خط واقعی؛ بدون تغییر main/PR دیگری |

## ۵. مبدأ و وابستگی‌های مستقل این دور

| مبدأ pinned | مسیر/تابع و dependency | منطق منتقل/تطبیق‌شده | مقصد |
|---|---|---|---|
| Tincan e71638d20cde9e94a9c77b7dbb35cf83c23499b1 | internal/history/web_poll.go:rateLimitBackoff, waitReply (clock, Relay/authRequest, site rules) و internal/history/dots_out.go:dotWork/reconcileAsk | bounded read budget، backoff و حفظ account hold؛ stable-text completion و Relay/auth وارد نشده | retry.go/read_hold.go/recovery.go؛ RecoverFeed/PG tests |
| Beeper 41aa81b244ff564a7d462b6cd411742ba7489364 (سند اولیه 99a7e1d...) | pkg/connector/client.go:advanceCursor, poll و backfill.go:fetchHistoryPage؛ Client/login/Matrix وابسته | حفظ cursor فقط پس از مصرف، resync، recovery local؛ نه wire schema/auth/Matrix | checkpoint.go, recovery.go؛ PG restart/signal |
| Beeper همان | pkg/chatgpt/thread.go:Thread, TaskTurns وابسته به upstream room/attachment auth | الزام correlation task/result؛ نه endpoint و نه auth | task_result.go؛ exact terminal/parts tests |
| Beeper همان | pkg/connector/confirmations.go:answerConfirmation, submitDecision وابسته به Matrix event/portal و API fingerprint؛ persist-before-side-effect | invariant تصمیم صریح به تعریف مشاهده‌شده و یک تلاش؛ بازطراحی Go/PG مستقل، بدون Matrix/credential | approval.go, approval_journal.go, migration 269؛ PG stale choice/replay/reconciliation |
| Beeper همان و native Sub2API main a808bfac... | pkg/connector/incoming_media.go:messageAttachments، pkg/chatgpt/media.go:Upload، download.go:DownloadAttachment وابسته به API/auth؛ native MediaManifest.Stream | scope، attachment metadata و byte validation، reuse مستقیم manifest بومی؛ URL/transfer خصوصی استفاده نشده | attachment.go؛ scope/filename/size/MIME/data/revoke |
| Sub2API+ main مبنا | native scheduler/pin, gateway auth, WSS/CDP, Ops sink، migrations | همان امکانات بومی، بدون import runtime هر دو پروژه و بدون جایگزینی auth | route/service/handler/native tests و Go package/Race؛ trace sheet |

## ۶. گیت واقعی و Test Harness مالک

از نسخهٔ clean همان شاخه استفاده شود:

    git fetch origin
    git switch docs/dot-connector-auth-research
    git pull --ff-only origin docs/dot-connector-auth-research
    make build-frontend
    make build-backend
    cd backend
    go build -o bin/chatgpt-browser-agent ./cmd/chatgpt-browser-agent

[راهنمای استقرار اصلی](../deploy/README.md) و [راهنمای OpenCode/Probe](../tools/dot-opencode/README.md) نسخه مشترک Gateway و Agent، فعال‌سازی صریح probe، pin مالک، گروه و grant عددی محلی را توضیح می‌دهند. بدون local authorized configuration هیچ account discovery یا پیام ارسال نمی‌شود. فایل/اعتبارنامهٔ واقعی در cloud استفاده نشده.

گام نخست مالک: در محیط مجاز خودش با حساب آزمایشی، Gateway و Browser Agent از **همان HEAD** ساخته شوند، probe طبق README فعال و جفت‌سازی مالک تأیید شود؛ سپس در tools/dot-opencode:

    npm ci --ignore-scripts
    node smoke.mjs default YOUR_CONFIGURED_COMPOUND_DOT_ID --diagnose
    # پس از یک پیام دستی بی‌خطر در همان Dot و ظاهر شدن پاسخ، با رعایت cooldown دوباره:
    node smoke.mjs default YOUR_CONFIGURED_COMPOUND_DOT_ID --diagnose
    node smoke.mjs default YOUR_CONFIGURED_COMPOUND_DOT_ID --audit

فقط دو JSON redacted diagnostic؛ نه Cookie/token، نه متن/HTML، نه identifier واقعی در چت. --audit عمداً exit 3 برای پذیرش ناقص دارد؛ 1 خطای probe/config. موفقیت probe یا تغییر شمارنده‌ها اثبات ارسال، room یا feed نیست. بررسی evidence مالک باید با یک قرارداد مجاز و به‌طور مستقل احراز‌شده منتهی به طراحی adapter شود؛ در غیر این صورت قابلیت غیرفعال می‌ماند. **خود تست مالک به‌تنهایی مسیرهای absent را پیاده نمی‌کند.** بعد از احراز قرارداد، اجرای عملی هر ۱۶ الزام، جداسازی دو حساب Plus، رویداد/Restart، فایل، approval و لاگ واقعی همچنان لازم است. هیچ Merge یا تغییر main مجاز نشده.

### ارتباط با تست‌های مبدأ

تست‌های Tincan در internal/history/ratelimit_test.go (TestWebRateLimitWaitsRetryAfter، TestWebRateLimitBacksOffExponentially، TestWebRateLimitBudgetAndCooldown) و internal/history/dots_out_test.go (TestDotOutAskWithLostResponseIsAdopted، TestDotOutAskIsNotResentWhenItsRecordIsNotSaved، TestDotOutGapNoteOnTiedTimestamp) برای invariants خواندن/backoff/recovery و منع blind resend بازخوانی شدند؛ در مقصد، testهای PostgreSQL، RecoverFeed و Coordinator با scope/ack سخت‌گیرانه، نه import Relay یا heuristic پایان، جایگزین شدند. Beeper pkg/connector/confirmations_test.go (TestConfirmationCommandPersistenceAndOwnership، TestConfirmationRenderingAndRevisions) و pkg/chatgpt/elicitation_test.go (TestBooleanConfirmationWireContract) شاهد مبدأ approval هستند؛ آزمون‌های جدید native revision/owner/replay و DB مستقیم را کنترل می‌کنند، به wire contract خصوصی Beeper وابسته نیستند. تست‌های upstream در این دور اجرا نشدند؛ انتقال رفتار و شواهد محلی مقصد مستند شده است.

## ۷. شواهد اجرای نهایی همین متن کد

- Go 1.27.5؛ PostgreSQL 17.12 مستقل روی TCP loopback و schema تصادفی با داده‌های کاملاً ساختگی. Race و تست کامل سه بسته dotidentity، dotconnector، chatgptbrowseragent: **PASS**، شامل upgrade migrations 258/259/262–269، تریگر approval native lock، read lease/hold، restart/ack، re-pair و ۱۲ درخواست رقابتی. TestJournalPostgres صریحاً با DSN محلی اجرا شد؛ سرویس DB فقط در طول تست فعال بود.
- Gateway/service/handler/routes/middleware: **۴/۴ بسته PASS** با همان overlay تست دورهٔ قبل؛ فقط تست‌های نامرتبط از compile حذف شدند، هیچ سورس production یا تست نگه‌داشته‌شده تغییر نکرد. دستور بازتولید overlay در [گزارش قبل](DOT_CONNECTOR_STATIC_AUDIT_16_FA.md#بازتولید-اجرای-هدفمند) آمده است. suite سراسری همهٔ ماژول‌ها اجرا نشده و از CI به‌عنوان شاهد استفاده نشد.
- Go vet dotconnector/chatgptbrowseragent و Build باینری Linux Browser Agent: **PASS**. باینری به حساب واقعی متصل نشد.
- OpenCode Node: **۱۲/۱۲ PASS** و Typecheck PASS؛ payload/HTTP loopback و SDK fixture، نه حساب واقعی. Chromium: **۳/۳ PASS** با صفحه‌های ساختگی و همهٔ درخواست‌های خارج fixture مسدود.
- Frontend: فایل‌های src در workspace آزمون با فایل‌های واقعی پروژه برابر بودند؛ Vitest چهار فایل **۱۱/۱۱ PASS** و Full Typecheck (vue-tsc --noEmit) **PASS**. Production bundle با lockfile ثابت، pnpm 10.30.0 و Vite 5.4.21 در workspace مستقل و فایل‌های قانونی هم‌نسخه **PASS** در 31.06 ثانیه؛ هشدار اندازهٔ chunk غیرمسدودکننده. محدودیت حافظهٔ Build گزارش قبلی در این دور با انتقال cache موقت به دیسک حل شد. هیچ فایل bundle در PR کامیت نمی‌شود.

وضعیت PASS در ماتریس به شواهد همین دور اشاره دارد. آزمون حساب Plus، اجرای CLI عملیاتی دوسویه، پذیرش event/file/approval واقعی یا اعتبار خود قرارداد upstream همچنان انجام نشده‌اند.

## ۸. بازبینی مستقل پوشش CI و امنیت پس از راند محلی

در ردیابی معکوس مسیرها، دو شکست واقعی CI مربوط به آخرین HEAD قبلی (4d315c6) و lint مستقل بررسی شدند؛ نتیجهٔ CI را صرفاً به محدودیت بودجه نسبت ندادیم. [لاگ Route](https://github.com/Adiuse/sub2api-/actions/runs/51304953551/job/158489165322) و [لاگ lint](https://github.com/Adiuse/sub2api-/actions/runs/51304953551/job/158489164783).

- **F08 / X06.B:** TestEveryGatewayPOSTRouteIsClassifiedForPromptAuditCoverage واقعاً برای /sub2api/dot/probe شکست می‌خورد. با لحاظ قرارداد strict و محدود به Dot ID/candidate flag، مسیر خواندنی را با دلیل صریح no-prompt به manifest اضافه کردم. قاعدهٔ الزام پوشش تمام POSTها دست‌نخورده است؛ TestDotGatewayHandlerScope رد payload حاوی متن را اثبات می‌کند.
- **F09 / X04.B:** TestGatewayLocalOpenAIRoutesAndVariationPolicy در اجرای CI انتظار 404 داشت اما 500 می‌گرفت. دقیقاً همان test را در checkout موقت **detached main** در a808bfac اجرا کردم و همان شکست 404→500 را بازتولید کردم. علت: mock چهار پارامتر را انتظار دارد درحالی‌که Store.Get از PR6 روی main شرط browser_account_id=$5 دارد. تنها fixture را برای شرط SQL و پارامتر پنجم صفرِ owner بدون pin اصلاح کردم؛ سورس storage/Responses production تغییر نکرده است. اجرای کامل بسته Route با tags unit بعد از اصلاح PASS.
- **F10 / lint:** unchecked Close/Rollback/Hash.Write، پیام خطای uppercase و SA4000 تست digest را اصلاح کردم؛ آزمون deterministic واقعاً دو مقدار جدا محاسبه و مقایسه می‌کند. نسخهٔ golangci-lint همان CI (2.14.0) از release رسمی و با SHA256 تأییدشده استفاده شد. lint کامل دو بسته dotconnector و chatgptbrowseragent با تنظیمات مخزن **0 issues**. اجرای overlay برای بسته‌های بزرگ خطای unrelated unused ناشی از کنارگذاشتن تست‌ها ایجاد کرد؛ آن را PASS کل lint ثبت نکردم.
- **F11 / X06.C:** [Security job قبلی](https://github.com/Adiuse/sub2api-/actions/runs/51304953430/job/158489168277) به‌دلیل Axios 1.20.0 شکست خورده بود؛ وابستگی در pinned main نیز دقیقاً همان است و Admin API از Axios استفاده می‌کند. طبق [advisory رسمی GHSA-6746-99mh-37fc](https://github.com/advisories/GHSA-6746-99mh-37fc)، نسخهٔ امن 1.21.0 است. تنها axios مستقیم در package.json و ورودی/نسخه/integrity آن در lock به‌روز شد؛ pnpm lockfile-only به‌طور پیش‌فرض ده‌ها dependency نامرتبط را هم به‌روز می‌کرد، پس تغییرات نامرتبط را وارد نکردم. Metadata رجیستری رسمی نشان داد چهار وابستگی قدیمی Axios همچنان با رنج نسخهٔ 1.21.0 سازگارند. Frozen install نسخهٔ 1.21.0 را تأیید کرد و audit جدید دیگر advisory Axios را گزارش نکرد. هیچ exception جدید اضافه نشد.
- Security audit سراسری frontend هنوز دو advisory تازه/موجود در transitives مستقل از Dot را گزارش می‌دهد: parse5 7.3.0 از مسیر LobeHub → rehype-github-alerts (اصلاح نیازمند major 8.1.1+) و es-toolkit 1.45.1 از LobeHub UI. این دو دقیقاً در lockfile main هم موجودند و تغییرات Dot واردشان نکرده است. با توجه به دامنهٔ این PR و احتمال تغییرات گستردهٔ dependency، به‌عنوان یافتهٔ جداگانهٔ baseline گزارش شده‌اند؛ نه نقص مختص Dot، نه آزمون نیازمند سیستم مالک، نه CI security سبز.

این مرحله در CSV با ردیف‌های X04.B، X06.B، X06.C، X09.B و X10.A تکمیل شده است. اصلاحات اخیر نیز دوباره در تست‌های محلی و بازبینی reverse trace بررسی شدند.

### بازآزمایی پس از یافته‌های CI و ارتقای Axios

- detached main a808bfac: اجرای دقیق TestGatewayLocalOpenAIRoutesAndVariationPolicy با tags unit واقعاً 404→500 را بازتولید کرد. PR7 پس از تصحیح fixture و manifest no-prompt: اجرای **تمام بسته Route با tags unit، بدون regex محدودکننده PASS**؛ در اجرای دوم با سورس نهایی نیز PASS. این یافته‌ها owner-runtime gap نیستند و حل شدند.
- PostgreSQL/Race سه بسته روی سورس پس از اصلاح lint و route checks PASS؛ DB واقعی آزمایشی، TestJournalPostgres صریحاً اجرا شد. وظایف lint/checks بدون حساب واقعی هستند.
- Axios 1.21.0 نصب frozen با موفقیت، ۵۱ تست در ۶ فایل (۳۳ API client، ۷ token refresh، ۱۱ آزمون Dot/UI/i18n) PASS، Typecheck کامل PASS؛ اجرای concurrent Vite و lint بزرگ به‌خاطر حافظه kill شد، اجرای مجدد جداگانه Production Vite Build **PASS در 35.23 ثانیه**.
- Gateway binary: دستور واقعی make build در backend با Go 1.27.5 و CGO_ENABLED=0، ldflags نسخه 0.2.28 و خروجی bin/server، **PASS** روی کد اصلاح‌شده. باینری کاربر یا cloud هرگز اجرا/متصل به حساب واقعی نشد. هر دو Build frontend/backend و Build Agent در این دور موفق شدند.
- اجرای golangci-lint 2.14.0 روی کل مجموعه بسته‌های service/handler/routes/middleware/Dot با testهای نامرتبط بدون overlay به‌علت compiler memory limit متوقف شد. lint کامل دو بسته Dot و Browser Agent با تنظیمات مخزن ۰ issue؛ cross-package overlay ابتدا تنها unused در فایل‌های نامرتبط با حذف تست‌های خارج scope گزارش کرد. هیچ خطای پیشین مربوط به Dot در این خروجی بازتولید نشد. نتیجهٔ نهایی lint تغییرات با overlay و فیلتر diff جداگانه در پایان ثبت می‌شود. هیچ ادعای PASS کل CI/کل تست‌های مخزن نداریم.

پس از این اصلاحات یک مرور نهایی ردیف‌به‌ردیف و معکوس entrypointها، source constraints و شواهد انجام شد: در محدودهٔ آزمون‌های نهایی Dot، نمونهٔ نقض استاتیک قابل‌رفع دیگری بازتولید نشد. موارد قرارداد زنده، adapterهای mount‌نشده و یافته‌های امنیتی unrelated baseline از PASS محلی جدا باقی می‌مانند.

**نتیجهٔ نهایی lint تغییرات:** golangci-lint 2.14.0 با همان تنظیمات مخزن، overlay فقط حذف تست‌های خارج دامنهٔ بررسی و --new-from-rev=a808bfac65d1466d273262198cb84bf9098a6ad8 روی service، handler، routes، middleware، dotconnector و chatgptbrowseragent: **0 issues**. اجرای کامل بسته Route (unit tag) و سپس چهار بستهٔ هدفمند بدون تغییر production و با overlay تست‌های نامرتبط، مجدداً PASS شدند. Cross-lint سراسری همهٔ تست‌های مخزن به دلیل Compile حافظه محدود، به‌عنوان PASS ادعا نمی‌شود.

## ۹. پیگیری شکست متناوب CI پس از dc9a343 (R16.A / X02.A)

[شکست واقعی unit در PR](https://github.com/Adiuse/sub2api-/actions/runs/51311869968/job/158512867500) در TestCreateAgentExecutionContextUsesNamedIsolatedWorld، خط ۹۲، به‌صورت «browser debugging connection is closed» ثبت شد. اجرای همان آزمون قدیمی به تعداد ۱۰۰۰ بار در دو وضعیت پردازنده محلی شکست را بازتولید نکرد؛ بنابراین تنها به اجرای تکراری اکتفا نشد.

**F12:** در cdp.go مسیر readLoop پاسخ را به waiter بافرشده می‌فرستد و پس از EOF، finish کانال done را می‌بندد. وضعیت هم‌زمان آماده بودن waiter و done در select فرمان باعث انتخاب تصادفی خطای قطع اتصال، حتی پس از دریافت پاسخ معتبر، می‌شود. در تست جدید TestCDPReplyBeforeDisconnectIsNotLost این ترتیب به‌صورت کنترل‌شده ایجاد شد؛ روی منطق قبلی (فقط استخراج بدون تغییر تابع انتظار) واقعاً FAIL ثبت شد. اصلاح production: فرمان ثبت‌شده فقط از waiter یا لغو context نتیجه می‌گیرد؛ finish همچنان همهٔ انتظارهای بدون پاسخ را با خطای واقعی خاتمه می‌دهد و پذیرش فرمان جدید پس از done ممنوع است. هیچ retry خودکار، ارسال اضافه، یا تغییر در قرارداد upstream ایجاد نشد.

fixture موفق isolated-world تا مصرف پاسخ باز می‌ماند؛ آزمون مستقل CDP با WebSocket واقعی loopback سه حالت پاسخ و سپس EOF، خطای فرمان و سپس EOF، و EOF بدون پاسخ را آزمایش می‌کند. آزمون لغو نیز حذف صرفاً انتظار متعلق به فرمان لغوشده و خاتمهٔ انتظار دیگر توسط finish را کنترل می‌کند. نتیجهٔ اجرای محلی: ۱۰۰۰ تکرار مجموعهٔ آزمون‌های CDP و isolated-world و ۱۰۰ تکرار همان مجموعه با Go Race، هر دو PASS؛ آزمون Race کامل بستهٔ chatgptbrowseragent و go vet همان بسته نیز PASS. این اصلاح به CI سبز فعلی یا آزمون مالک وابسته نیست. وضعیت ۵۸ ردیف ماتریس و شکاف‌های واقعی قرارداد/پذیرش زنده تغییری نکرده‌اند. نتیجهٔ CI روی کامیت جدید تا پایان اجرای workflow تأیید نشده است.

بازبینی نهایی همین اصلاح: Build باینری Browser Agent با CGO_ENABLED=0 موفق شد؛ golangci-lint 2.14.0 (آرشیو رسمی با SHA256 مطابق checksum انتشار) روی کل بستهٔ chatgptbrowseragent با تنظیمات مخزن ۰ issue گزارش کرد. هیچ‌یک به حساب واقعی متصل نشدند.

## ۱۰. F13 — یافتهٔ واقعی محیط آزمایشی مالک: زمان Hold و JSON (R02.A / R16.A)

در محیط مستقل PR7 روی سیستم مالک، ساخت حساب آزمایشی با POST موفق 201 بود، اما GET فهرست و GET جزئیات حساب 200 با خطای Gin زیر و بدنهٔ ناقص برمی‌گشت؛ جدول خالی و پنجره Pairing بدون حساب بود. Cache زمان‌بند نیز همان حساب را به دلیل عدم امکان encode کنار می‌گذاشت.

- وضعیت PostgreSQL: timezone = Asia/Shanghai؛ مقدار temp_unschedulable_until برای browser_agent:unpaired به 10000-01-01 07:59:59+08 تبدیل شده بود.
- خطا: json: error calling MarshalJSON for type *time.Time: year outside of range [0,9999].
- علت: sentinel قدیمی، 9999-12-31 23:59:59 UTC، با offset مثبت به سال 10000 تبدیل می‌شود. در cloud با تست JSON روی منطق قبلی (استخراج بدون تغییر مقدار) خطا مستقلاً بازتولید شد. اصلاح مقدار به 9999-12-30 00:00 UTC با حاشیهٔ زمانی کافی؛ Hold همچنان بلندمدت و fail-closed است. مسیر ایجاد، pairing، reconnect و startup همان متغیر را مصرف می‌کنند.
- Migration 270 فقط زمان دقیق sentinel قدیمی با reason متعلق به Browser Agent و در ردیف حذف‌نشده را تبدیل می‌کند. reason و سایر Holdها، حساب‌ها، داده‌های هویتی و مجوزها دست‌نخورده هستند. Migration idempotent است و زمان update را تنها برای ردیف‌های تغییر یافته به‌روز می‌کند.
- Regression مستقل روی ۲۷ offset از UTC−12 تا UTC+14، ۱۰۰ دور و ۱۰۰ دور Race PASS (Go 1.27.5). Migration با PostgreSQL 17.12 واقعی و دادهٔ ساختگی در جدول TEMP و transaction برگشت‌پذیر PASS: دقیقاً دو Hold موردنظر اصلاح، Hold دستی، pairing کوتاه و ردیف حذف‌شده حفظ، JSON در +08 معتبر، اجرای دوباره صفر تغییر. تست کامل بسته migrations و vet همین فایل‌ها PASS. شواهد مالک مربوط به نسخه قبلی d53a810 است؛ بازآزمایی UI و pairing روی نسخه اصلاح‌شده و پذیرش زنده Dot هنوز باز است. هیچ حساب واقعی به محیط cloud متصل نشده و PR همچنان Draft است.

## ۱۱. F14 — نمایش علت شکست Pairing و اعتبار ۱۵ دقیقه (R02.A / R16.A / X02.A)

مالک در محیط آزمایشی مستقل، Browser Agent را با profile dot-pr7 شروع کرد ولی intent ثبت‌شده در DB به profile default مربوط بود. Agent مکرراً فقط code=unknown گزارش می‌داد؛ هیچ binding ثبت نشده بود. علت دقیق HTTP یا WSS در همان تلاش قدیمی قابل تشخیص نبود و از mismatched profile به تنهایی نتیجه نگرفتیم که بستهٔ درخواست واقعاً به Gateway رسیده است.

- کد جدید یک‌بارمصرف ۱۵ دقیقه معتبر است؛ سقف پنج تلاش proof ناموفق، hash، scope مالک و حساب، TLS/loopback و جلوگیری از replay حفظ می‌شوند. مدت واقعی insert و پاسخ CreatePairing با mock SQL و زمان سرور مستقل بررسی شد. متن UI انگلیسی/چینی و راهنما به‌روز هستند.
- Gateway بعد از تطابق hash کد، دلیل ثابت و غیرحساس را برای expired، locked، profile mismatch، browser settings mismatch، proof/clock و consumed/superseded اعلام می‌کند. تطابق تنظیمات قبل از offer اعتبارنامه نیز بررسی می‌شود؛ بازبینی transactional قبلی دست‌نخورده است. کد ناشناخته جزئیات intent را دریافت نمی‌کند.
- Agent از HTTP upgrade status (برای نمونه 403 یا 404) و دستهٔ DNS/TLS/timeout/refused/handshake، فقط reason allowlist و status عددی را ثبت و در خطای نهایی نشان می‌دهد. متن خام، URL، pairing code، credential، پاسخ upstream یا مقدار settings چاپ نمی‌شود. خطای 4xx قطعی اتصال اولیه به‌جای حلقهٔ نامحدود قطع می‌شود؛ این خطا به معنی revocation نیست و اعتبارنامهٔ ثبت‌شده حذف نمی‌شود. نرخ 429 و retry/reconnect حساب‌های متصل طبق سیاست قبلی باقی می‌مانند. v5 wire fields تغییری نکرده‌اند؛ Error فقط ممکن است label امن داشته باشد.
- آزمون کامل بسته Browser Agent، آزمون‌های تشخیص HTTP/WSS و حفظ اعتبارنامه با Race (۱۰۰ تکرار)، vet و Build Agent PASS. تست independent pairing reason (۱۰۰ تکرار) PASS. تست واقعی WSS loopback سرویس با SQL mock در حالت‌های outage، expired، wrong profile/settings، locked، stale proof، consumed و replay و تست صدور ۱۵ دقیقه PASS؛ overlay صرفاً تست‌های خارج scope را حذف کرد، production تغییر یا mock مستقیم نشد. پذیرش واقعی pairing مالک روی نصب جدید هنوز باز است. هیچ Merge یا تغییر main انجام نشده است.

## ۱۲. F15 — مسیر WebSocket در باینری embed (R02.A / R16.A / X04.A)

مالک پس از نصب 4edea83، Pairing جدید profile dot-pr7 را صادر و Agent را اجرا کرد. تشخیص امن جدید نشان داد اتصال قبل از ارسال hello با HTTP 200 و gateway_websocket_upgrade_rejected شکست می‌خورد. بررسی ترتیب ثبت route و middleware در SetupRouter و هر دو FrontendServer/ServeEmbeddedFrontend نشان داد /browser-agent/connect در shouldBypassEmbeddedFrontend وجود نداشت؛ بنابراین در باینری production دارای -tags embed، HTML SPA قبل از رسیدن به handler واقعی برگردانده می‌شد.

اصلاح فقط استثنای مسیر دقیق /browser-agent/connect است؛ شرط‌های امنیتی و احراز هویت WSS، TLS/loopback، pairing و device token دست‌نخورده‌اند. تست جدید با WebSocket واقعی loopback و هر دو middleware مدرن/قدیمی، روی سورس قبلی واقعاً HTTP 200 text/html و bad handshake دریافت کرد؛ پس از اصلاح HTTP 101، دریافت پیام fixture، HTTP ساده 400 و حفظ SPA مجاور در ۲۰ تکرار PASS شدند. برای اجرای سریع مستقل، فایل‌های واقعی embed، cache و helper واقعی GetNonceFromContext در یک module موقت مجزا با dist ساختگی و بدون serviceهای نامرتبط اجرا شدند. این آزمون اتصال واقعی حساب ChatGPT نیست. اجرای جداگانه تست WebSocket هدفمند در package کامل مخزن با tags embed نیز PASS شد (dist ساختگی، بدون حساب واقعی).

مالک آزمون ورود را به علت چند پنجره و ناتوانی در تکمیل CAPTCHA متوقف کرد. Start در Agent عمداً visibleSession و یک hiddenSession در پنجره مستقل minimized ایجاد می‌کند؛ رابطه علّی میان این معماری و CAPTCHA احراز نشده است. در این اصلاح هیچ تغییر fingerprint، رفتار challenge، مرورگر یا تلاش برای عبور از CAPTCHA انجام نشد. پذیرش واقعی مالک همچنان باز است و PR Draft باقی می‌ماند.

## ۱۳. F16 — پنجرهٔ ورود دستی، بدون فعالیت پس‌زمینه پیش از تأیید مالک

به درخواست صریح مالک، مسیر interactive initial pairing تغییر کرد. قبلاً Start بدون انتظار برای ورود دستی، هم visibleSession و هم hiddenSession می‌ساخت؛ هر دو به مقصد یکسان navigate و پنجره دوم minimized می‌شد. اکنون CLI تعاملی با کد Pairing ابتدا فقط پنجرهٔ ورود را ایجاد می‌کند؛ اگر صفحه about:blank اولیه یکتا و attach نشده باشد همان صفحه بازاستفاده می‌شود، وگرنه یک tab در پنجره موجود ایجاد می‌شود، بدون بستن صفحات دیگر. تا زمانی که مالک در ترمینال Enter نزند، هیچ پنجرهٔ پردازش جدید، binding fetch یا اتصال Pairing شروع نمی‌شود. Cancel، خطای تأیید و خروج مرورگر fail closed هستند. پس از تأیید دستی، پنجره مستقل minimized موردنیاز معماری فعلی ساخته و handshake و تأیید هویت مستقل مدیر طبق منطق قبلی اجرا می‌شوند. ورود دستی به معنی اثبات هویت یا اجازه عملیات نیست. local-only نیز بدون پنجره پردازش اجرا می‌شود؛ reconnect حساب ثبت‌شده و اجرای غیرتعاملی قدیمی تغییر کارکردی ندارند.

آزمون CDP loopback روی fixture، استفاده از تنها about:blank اولیه، عدم ایجاد و navigate پنجره پس‌زمینه و عدم نصب binding در مرحله ورود، زمان شروع پس از Enter، موارد انصراف، بسته‌شدن مرورگر، و fallback برای target مبهم/ناموجود را بررسی کرد. آزمون کامل بسته Browser Agent، صد تکرار Race روی تست‌های جدید، vet و Build CLI موفق شدند. هیچ حساب واقعی یا challenge در cloud بررسی یا تکمیل نشد. هیچ تغییر fingerprint، تغییر رفتار Cloudflare یا دور زدن CAPTCHA انجام نشده است. تعداد واقعی پنجره‌های ایجادشده توسط Chrome/OS و امکان ورود روی سیستم مالک باید جداگانه احراز بماند.

## ۱۴. F17 — تأیید صریح CLI و شواهد مالک

مالک اجرای Gateway روی 4c21ffb و پاسخ HTTP 101 مسیر WebSocket را تأیید کرد؛ در اجرای CLI با وجود گزارش عدم زدن Enter پس از پیام ورود، لاگ reconnect ثبت شد. بازخوانی main.go نشان داد ReadString قبلی هر newline از جمله پایان خط باقی‌مانده در ورودی ترمینال را تأیید تلقی می‌کرد. این نقص قطعی است؛ منشأ بایت‌های ورودی در اجرای مالک مستقلاً احراز نشده است. اکنون فقط خط کامل `READY` تأیید است؛ newline خالی، سایر ورودی‌ها، EOF بدون newline و Cancel اجازه شروع مرحله بعد را نمی‌دهند. بدون تغییر Gateway، احراز هویت، پروفایل، CAPTCHA یا رفتار سایت. تست CLI روی ورودی مصنوعی و pipe واقعی ۱۰۰ دور Race، تست کامل CLI و بسته Agent، vet و Build موفق شدند. ورود دستی مالک همچنان احراز نشده و CAPTCHA حل‌شده تلقی نمی‌شود.

## ۱۵. F18 — خاتمهٔ سالم پردازش مرورگر

مالک گزارش کرد Chrome معمولی صفحهٔ ورود را باز می‌کند، اما Chrome اختصاصی Agent خطای 600010 و پیشنهاد Restore دارد. علت شکست Cloudflare اثبات نشده است. در F17 مسیر آغاز Pairing پیش از تأیید صریح بسته شد؛ Gateway در مرحلهٔ انتظار دستی درخواست مستقلی برای ورود ندارد. خطای انتظار آماده‌شدن سند در ۲۵ ثانیه و فراخوانی Close بازبینی شد. Close قبلی پس از ارسال Browser.close بلافاصله Process.Kill را اجرا می‌کرد، حتی اگر مرورگر در حال نوشتن وضعیت پروفایل بود. Regression با subprocess واقعی و CDP مصنوعی در نسخه قبل با `signal: killed` شکست خورد. اکنون پس از درخواست خاتمهٔ سالم حداکثر پنج ثانیه منتظر خروج پردازش می‌ماند؛ فقط در صورت عدم خروج از Kill موجود استفاده می‌کند و قفل پروفایل تا خروج واقعی حفظ می‌شود. هیچ تغییر پروفایل، fingerprint، احراز هویت یا CAPTCHA انجام نشد. تست خروج طبیعی در ۲۰ تکرار Race، مسیر پردازش غیرپاسخ‌گو و خروج اجباری، تست کامل بسته Agent و CLI، vet و Build بررسی شدند. آزمون واقعی Chrome و تأیید ورود مالک همچنان باز است؛ این اصلاح صرفاً مدیریت چرخهٔ حیات پردازش را بهبود می‌دهد.

## ۱۶. F19 — مانع خارجی اعتبارسنجی ورود و حدود مسیرهای رسمی (2026-12-24)

**وضعیت: EVIDENCE GAP / EXTERNAL BLOCKER؛ نه PASS زنده و نه اثبات نقص جدید Gateway.**

شواهد مالک: Gateway روی `4c21ffb` پاسخ سلامت و HTTP 101 داده است. CLI روی `cc03caa` و سپس `0d02cee` با `go version -m` احراز شده؛ نسخه جدید خاتمه سالم را اصلاح می‌کند. در مرورگر Agent خطای Turnstile `600010` و صفحه `Stuck looping?` مشاهده شده، اما مرورگر عادی در آزمایش دستی صفحه ورود را باز کرده است. بررسی پردازش‌ها پس از توقف، هیچ Agent یا Chrome با پروفایل اختصاصی آزمایش را نشان نداده است. این بررسی عدم پردازش باقی‌مانده در همان زمان را اثبات می‌کند، نه همه شرایط گذشته. سیستم مالک در این نشست به محیط توسعه متصل نیست؛ نتیجه نشست واقعی یا عبور از challenge احراز نشده است.

در `agent.go`، `browserArgs` و `createPageTarget` مرورگر اختصاصی را تحت CDP هدایت می‌کنند؛ در `remote.go`، `manualLogin` و `waitForOwnerLogin` در ورود تعاملی جلوی شروع پردازش پس‌زمینه و Pairing قبل از تأیید صریح را می‌گیرند. [مستند رسمی Cloudflare درباره مرورگرهای پشتیبانی‌شده](https://developers.cloudflare.com/cloudflare-challenges/reference/supported-browsers/) محیط مرورگر خودکار را برای حل challenge تولید پشتیبانی نمی‌کند؛ [کدهای رسمی Turnstile](https://developers.cloudflare.com/turnstile/troubleshooting/client-side-errors/error-codes/) خانواده 600 را شکست عمومی challenge می‌داند. این شواهد احتمال محدودیت محیط خودکار را تقویت می‌کنند، اما علت داخلی تشخیص هر درخواست در اختیار پروژه نیست. پیام Restore از نقص چرخه حیات F18 قابل توضیح است؛ رابطه علّی آن با CAPTCHA اثبات نشده است. توقف retry و ارجاع به [راهنمای ورود OpenAI](https://help.openai.com/en/articles/7426629-why-cant-i-log-in-to-chatgpt) و [پشتیبانی](https://help.openai.com/en/articles/6614161-how-can-i-contact-support) مسیر بررسی این خطای upstream است. هیچ اقدامی برای تغییر fingerprint، انتقال نشست یا عبور مصنوعی از اعتبارسنجی انجام نمی‌شود.

| گزینه رسمی | واقعاً چه چیزی فراهم می‌کند؟ | نتیجه برای قرارداد PR7 |
| --- | --- | --- |
| [Sign in with ChatGPT برای OSS](https://developers.openai.com/siwc/token-sharing-open-source) | احراز هویت کاربر و درخواست‌های مجاز Responses API در صورت واجد شرایط بودن | صریحاً دسترسی به تاریخچه ChatGPT یا context حساب نمی‌دهد؛ معادل اتصال به همان Dot نیست |
| [کامپیوتر متصل Dot](https://learn.chatgpt.com/docs/dots/computers-and-apps) | اجازه کار Dot روی فایل‌ها و ابزارهای کامپیوتر از برنامه رسمی | برای کار محلی مسیر مجاز است، نه API خارجی OpenCode به همان Dot؛ وضعیت اتصال HP فعلاً احراز نشده |
| [کانال‌های رسمی Dot](https://learn.chatgpt.com/docs/dots/channels) | ارتباط مستقیم مالک با همان Dot از ChatGPT و کانال‌های مجاز در دسترس حساب | برای پیام‌رسانی کاربرد دارد، اما قرارداد API برای ارسال/دریافت مستقیم OpenCode، تاریخچه، event، task یا approval ۱۶ الزام اثبات نشده است |
| [Custom MCP در ChatGPT](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt) | ارائه ابزارهای سرویس به ChatGPT تحت مجوز Workspace | جهت اتصال و قرارداد متفاوت است؛ پشتیبانی همان Dot و قرارداد کامل PR7 احراز نشده و در تصمیم فعلی مالک خارج از اسکوپ است |

نتیجه: سند رسمیِ قابل استناد برای API بیرونیِ همان Dot با ۱۶ الزام PR7 در منابع بررسی‌شده پیدا نشد. مسیر browser automation فعلی برای ورود مالک به مانع خارجی برخورد کرده است. هیچ جایگزین را به‌عنوان پشتیبانی کامل معرفی نمی‌کنیم؛ Gateway محلی و اصلاح‌های آزموده‌شده حفظ می‌شوند و PR Draft و unmerged می‌ماند. تست‌های fixture مستقل از challenge تولید قابل اجرا هستند؛ آنها را به‌جای شواهد پذیرش زنده نمی‌پذیریم.
