# ممیزی مستقل استاتیک ۱۶ الزام Dot Connector

مبنای بررسی: `29e3dceb31a5bd4cd91be59faa53d9e709153398`، Draft PR7. main مبنا `a808bfac65d1466d273262198cb84bf9098a6ad8`. دامنهٔ بررسی: زنجیرهٔ کامل موجود از UI و OpenCode تا Gateway، native Browser Agent WSS/CDP، journal و DB، و بازخوانی قراردادهای مستقل از upstream. نه حساب واقعی، نه feed خصوصی، نه مسیر جایگزین احراز هویت.

## روش و وضعیت

- کلیهٔ فایل‌های تغییرکرده نسبت به main و مسیرهای اتصال در source واقعی خوانده شدند. معیارها از اسناد اصلی و ماتریس قبلی استخراج شدند؛ نتیجهٔ قبلی مبنای فرض PASS نبود.
- PASS-LOCAL یعنی رفتار موجود در کد به‌طور مستقل با تست یا مثال نقض محلی بررسی شده است؛ **به هیچ وجه PASS پذیرش واقعی نیست**.
- BLOCKED-CONTRACT یعنی پیاده‌سازی/اتصال واقعی یک مسیر لازم است، اما قرارداد مجاز upstream، هویت room/receipt یا نوع event/action هنوز اثبات نشده است. این تنها «تست runtime باقی‌مانده» نیست: بعد از احراز قرارداد، توسعهٔ adapter، اتصال و تست مستقل لازم خواهد بود.
- در وضعیت فعلی هیچ مسیر write/history/file/approval برای Dot mount نشده و نباید با ساخت fixture یا یک boolean تأییدشدهٔ فرضی آن را عملیاتی گزارش کرد.

## یافته‌های مستقل، اصلاح و regression

| # | مثال نقض قبل از اصلاح / علت ریشه‌ای | اصلاح | شاهد |
|---|---|---|---|
| A1 | کنترل group و allowlist فقط در Handler بود؛ فراخوانی service یا تغییر عضویت هنگام Reserve می‌توانست بررسی نهایی قبل WSS را دور بزند | `ProbeGrantedDotUI` با grant و pin در service؛ کنترل owner/eligibility/group قبل از Reserve، قبل dispatch و پس از response؛ Admin نیز gate داخلی دارد. بازبینی ready/heartbeat در آخر. Admin JSON query و header سخت‌گیرانه | `TestDotUIGrantedServiceCannotBypassGroupOrTarget`، `TestDotUIOnlyOwnerOperation`، `TestDotGatewayAccountEligibility` |
| A2 | `lastDotProbe` در حافظهٔ connection بود؛ reconnect/re-pair/Gateway جدید فاصلهٔ ۱۰ثانیه را reset می‌کرد | migration 267، `ReserveProbeHold`: قفل native binding با administrator/current profile/lease و hold اتمیک per-account؛ بدون تغییر limit حساب یا جایگزینی حساب | `TestJournalPostgres`: ۱۲ درخواست رقابتی، یک پذیرش؛ owner جعلی رد، حساب مستقل، re-pair و انقضای hold |
| A3 | پر بودن pending queue، خطای عمومی 409 می‌داد؛ caller لغوشده می‌توانست بعد از انتظار writer lock هنوز WSS navigation صادر کند | `writeDotProbe` بازبینی cancellation/lease/revoke زیر قفل WSS و deadline محدود، busy از همان کد 429 Dot | `TestDotUIBusyAndCanceledBeforeDispatch`، `TestDotUIQueuedWriterCannotNavigateAfterCancellation` و آزمون نگاشت خطا |
| A4 | `Target.closeTarget` بی‌اعتنا به پاسخ؛ Chromium واقعی نشان داد success پیش از نابودی target بازمی‌گردد. about:blank بین نمونه‌ها نیز شمارش پایداری را reset نمی‌کرد؛ composer بدون مساحت و content-visibility:hidden قابل دسترسی گزارش می‌شد | `closeDotTarget` فقط target ساخته‌شده را می‌بندد، نابودی آن را با ID و مهلت محدود بررسی می‌کند، و در ناموفق بودن cleanup نتیجهٔ موفق نمی‌دهد؛ شمارش blank reset و composer بدون مساحت/محتوای پنهان رد می‌شود. هیچ عنوان/URL/متن target دیگر استفاده یا لاگ نمی‌شود | `TestDotUIProbeCDP/cleanup-unconfirmed`، `TestDotUIEvidenceCDPSettling`، Chromium واقعی synthetic: ابتدا مثال نقض باقی‌ماندن target پس از close موفق، سپس انتظار محدود و حفظ tab دیگر |
| A5 | JSON.parse کلیدهای تکراری یا escaped alias را normalize می‌کرد؛ receipt جعلی/متناقض یا evidence دوپهلو می‌توانست پذیرفته شود | کلاینت Node پاسخ JSON دقیق و bounded را قبل از اتکا به داده بررسی می‌کند، کلید تکراری/alias/فیلد اضافی job رد، body خطای HTTP دور ریخته می‌شود | `strict response JSON rejects duplicate or case-aliased evidence and extra job fields` |
| A6 | Admin UI نتیجهٔ قبلی را در disable/enable قابلیت یا تغییر lifecycle با همان agent/profile دوباره نمایش می‌داد؛ draft غیرboolean و readiness truthy پذیرفته می‌شد | `dotProbeState.ts` snapshot دقیق حساب/agent/profile/حالت/قابلیت، watcher همزمان و بازبینی epoch/scope قبل نمایش؛ shape دقیق redacted response | تست واقعی component با API ساختگی `BrowserAgentPairingModal.dot.spec.ts` (نتیجهٔ درحال انتظار بعد از disable و re-enable نمایش داده نمی‌شود؛ payload نامعتبر رد) و `dotProbeState.spec.ts` |
| A7 | مصرف‌کنندهٔ feed کل Binding شامل HMAC key را بدون نیاز دریافت می‌کرد؛ caller لغوشده و consumer بی‌اعتنا به ctx می‌توانست در fixture ack خود را commit کند | رابط consumer فقط PageDelivery و FeedPage می‌گیرد؛ کنترل cancellation پیش از resolve و بعد از مصرف؛ pending حفظ می‌شود، data مصرف بدون موفقیت معتبر ثبت نمی‌شود | `TestDeliveryCanceledCallerDoesNotAcknowledge`، `TestDeliveryOnlyAfterDurableCorrelatedAck` و تست PostgreSQL restart/ack |

## ماتریس الزام ↔ producer ↔ binding ↔ validator ↔ DB/integration ↔ test/result

| # | الزام / criterion | Producer و Binding موجود | Validator / Business logic / DB / integration / regression | نتیجهٔ استاتیک موجود / مانع دقیق |
|---|---|---|---|---|
| 1 | کشف واقعی Dot | `index.ts` connections/targets → `GET /v1/sub2api/dot/targets` → authenticated API-key/pin | `ResolveDotGatewayGrant`، account/group/owner active و native session Status؛ هیچ crawling یا fallback. `TestDotGatewayGrant`، route scope، Node HTTP/SDK | PASS-LOCAL فقط allowlist صریح؛ BLOCKED-CONTRACT برای discovery واقعی و انتخاب room |
| 2 | Dot/owner/room تأییدشده | Admin Modal → Admin probe; OpenCode → Gateway probe؛ `ProbeGrantedDotUI` → WSS → native bound identity | `CheckDot*Account`، Status + scope + lease + post-check، `dotidentity` compound ID، migration 264، `Journal.transaction`. تست owner/group mismatch، wrong page و 129-char ID | PASS-LOCAL برای مالک binding و URL صفحه؛ BLOCKED-CONTRACT برای owner/Dot/room واقعی؛ هر پاسخ `room_verified=false` |
| 3 | ارسال UI و receipt | فقط `dot.ui.probe`، هیچ ارسال UI mount نشده | محدودیت composer، blocked/dialog، draft، exact URL، isolated world، cleanup، 3 Chromium fixture tests و CDP WSS test | PASS-LOCAL probe بدون click؛ BLOCKED-CONTRACT برای اتاق ثابت/receipt. هیچ پیاده‌سازی کلیکِ حدسی |
| 4 | ارسال مستقیم مجاز | `LocalHandler`/Coordinator.Submit (داخلی و mount نشده) → trusted Guard/Resolver/Transport | Reserve قبل ارسال، no second Send، unknown state، migration 262/265 dispatch guard و uniqueness؛ `TestCoordinatorRecoveryAndLateTask`، `TestLocalHTTPUncertainReplay`، PG re-pair | PASS-LOCAL قرارداد و ledger؛ BLOCKED-CONTRACT برای transport و permission واقعی؛ endpoint خصوصی اضافه نشده |
| 5 | multipart reply | قرارداد FeedPage/ReplyParts و `DeliverPage` داخلی | scope/generation/cursor و parent receipt دقیق، رد uncorrelated/gap، pending digest/ack؛ `TestFeedPartsAndCounterexamples` و `TestDeliveryOnlyAfterDurableCorrelatedAck` | PASS-LOCAL grouping و ack؛ BLOCKED-CONTRACT برای منبع parent/parts واقعی |
| 6 | Full history & pagination | قرارداد FeedPage با cursor، نه read API عملیاتی | maxPageItems/bytes، PreparePage/AcknowledgePage، migrations 263/266، item ID uniqueness، replay rollback و gap؛ PG race، restart و backfill 264 | PASS-LOCAL ذخیرهٔ cursor و جلوگیری از گم شدن قبل ack؛ BLOCKED-CONTRACT برای fetch پیوستهٔ تاریخچه از upstream |
| 7 | OpenCode دوسویه | SDK واقعی، `index.ts` 3 ابزار خواندنی، client داخلی submit/status/refresh فقط fixture | HTTPS/loopback، alias صریح، token محیط، reject redirects/duplicate keys و bounded response؛ Node loopback و registration, typecheck | PASS-LOCAL برای read-only client؛ BLOCKED-CONTRACT برای عملیات دوسویه و client مصرف‌کننده ثبت‌شده |
| 8 | async events/WS | WSS native Browser Agent برای probe و normalized FeedConsumer | scoped WSS request/result/error، configured limits و cancel؛ pending/ack محلی. آزمون peer واقعی WebSocket synthetic | PASS-LOCAL برای WSS probe و قرارداد مصرف؛ BLOCKED-CONTRACT برای event subscription upstream و event mapping |
| 9 | recovery lost messages | Coordinator.Refresh + Journal PreparePage/Checkpoint | Unknown never resend؛ pending محفوظ تا ack دقیق؛ reconnect/restart/digest/duplicate item/cancel. PG race و `TestDeliveryCanceledCallerDoesNotAcknowledge` | PASS-LOCAL recovery semantics و durable checkpoint؛ BLOCKED-CONTRACT برای بازیابی قابل‌تکرار واقعی/مصرف‌کننده خارجی؛ exactly-once خارجی ادعا نمی‌شود |
| 10 | dedup | Reserve + Observe + guard scope | PK مرکب، unique unresolved و receipt پایدار account/Dot/room/request، تریگر migration 265، re-pair آگاهانه، حساب حذف‌شده cascade؛ ۱۲ concurrent PG، ۲۴ synthetic requests، revoke | PASS-LOCAL dedup/guard؛ BLOCKED-CONTRACT برای رسید/شناسه واقعی و reconciliation مجاز hold قدیمی |
| 11 | long-running task | Submit/status/refresh داخلی، distinct acceptance from completion | bounded send/read timeout، intent/accepted/unknown، late task ID، no repeat، journal PG و Coordinator tests | PASS-LOCAL پذیرش asynchronous و state؛ BLOCKED-CONTRACT برای scheduler/worker و dispatch واقعی |
| 12 | وضعیت task | Coordinator.Status و Refresh داخلی → resolver/ledger | no inference از سکوت، task/message/terminal evidence immutable، revoke recheck، `TestTransitionsAndReplay` و `TestCoordinatorRevocationAtCommit` | PASS-LOCAL state validation؛ BLOCKED-CONTRACT برای وضعیت واقعی وظیفه |
| 13 | task results | evidence_ref و reply grouping/consumer داخلی | terminal only for accepted same receipt/task, no forged result, ack scope and no key export؛ journal و delivery tests | PASS-LOCAL evidence reference؛ BLOCKED-CONTRACT برای payload/result retrieval و تحویل مجاز واقعی |
| 14 | attachments | FeedItem.Attachments شناسه opaque، هیچ upload/downloader | ID/duplicate/count validation، no URLs/text stored، no arbitrary file/network routes؛ Feed tests/diagnostic count | PASS-LOCAL فقط metadata شناسه؛ BLOCKED-CONTRACT برای فایل، ownership/TTL/mime/size واقعی و transport. نام/نوع/مسیر upstream حدس زده نشده |
| 15 | explicit approval | `GatewayGuard.Authorize` داخلی؛ هیچ ابزار approval عملیاتی | حق submit فقط context مورداعتماد، رد کلید approved تزریقی و JSON ambiguity؛ UI probe در dialog متوقف، no auto-approval؛ Handler/CDP tests | PASS-LOCAL منع bypass/تأیید خودکار؛ BLOCKED-CONTRACT برای request ID و action binding واقعی، نمایش و تصمیم مالک و receipt. این قابلیت هنوز کامل نیست |
| 16 | errors/timeouts/limits/backoff | Node/HTTP/Gateway/WSS/native Agent/coordinator | typed v5 error، no raw body، 429/504، queue/cancel write، account scoped PG hold migration 267، scoped lease + cooldown، `ReadRetryDelay` فقط read؛ no auto retry/fallback. تست API+WSS + PG hold و browser cleanup | PASS-LOCAL برای probe و قرارداد retry/hold؛ BLOCKED-CONTRACT برای policy رویداد/dispatch واقعی و اجرای Retry-After منبع حقیقی |

## مرز پذیرش

بازبینی مسیرهای موجود پس از رفع موارد A1–A7: بررسی endpointهای mount‌شده در route registrations و API key middleware، نقاط تصمیم در Gateway، service و native WSS/CDP؛ مراحل DB مهاجرت و guard؛ lookup دوبارهٔ binding، state machine، feed replay، epoch UI، قرارداد JSON و تست‌های متناظر. هیچ یک از این مراحل مجوز کشف/خواندن/ارسال زندهٔ Dot یا استفاده از شناسه حدسی را ایجاد نمی‌کند. اگر createTarget timeout شود و شناسه هرگز به دست نیاید، یا اتصال CDP قطع شود، cleanup را نمی‌توان تضمین کرد؛ عملیات موفق گزارش نمی‌شود و هیچ target متعلق به کاربر به حدس بسته نمی‌شود.

تکمیل ۱۰۰٪ **کل** معیارها یا «فقط runtime test مانده» قابل تأیید نیست؛ ۱۶ معیار در جدول با مرز مستقل مشخص شده‌اند. وضعیت پذیرش واقعی PR7 همچنان ۱۳ FAIL، ۳ EVIDENCE GAP، ۰ live PASS. مرحله بعد تشخیص قرارداد واقعی مجاز و سپس تکمیل و آزمون adapter و اتصال است. main و Merge بدون تغییر.

## شواهد آزمون نهایی (بدون نشست واقعی)

- PostgreSQL 17.12 روی دیتابیس خالی و loopback، با migrationهای 258/259/262 تا 267 و داده کاملاً ساختگی. Go 1.27.5، `go test -race -p 1 -count=1 ./internal/pkg/dotidentity ./internal/pkg/dotconnector ./internal/pkg/chatgptbrowseragent` با DSN محلی: **PASS هر سه بسته**. Journal upgrade/re-pair، ack، hold و concurrency واقعی DB اجرا شدند؛ سرور آزمایشی متوقف شد.
- آزمون Gateway/service/handler/routes/middleware در اجرای معمولی با همهٔ بیش از هزار فایل تست service در زمان Compile به دلیل محدودیت حافظه kill شد. برای اجرای مستقل موردهای مرتبط، Go overlay فقط فایل‌های تست نامرتبط را از مجموعهٔ compile حذف کرد؛ **هیچ سورس production یا تست نگه‌داشته‌شده تغییر یا mock نشد**. در اجرای نهایی، service، handler، routes و middleware هر چهار بسته PASS؛ regex آزمون `^TestDotUI|^TestDotGateway|^TestBrowserAgentRouteScope|^TestOpsSystemLogSink_ShouldIndex`. فایل‌های تست نگه‌داشته‌شده: service: browser_agent_dot_ui_test.go، dot_gateway_grant_test.go، chatgpt_browser_agent_test.go، ops_system_log_sink_test.go، ops_repo_mock_test.go؛ handler: dot_gateway_test.go؛ routes: gateway_test.go؛ middleware: browser_agent_policy_test.go. این اجرای هدفمند، اجرای کامل suite سراسری نیست.
- `go vet` روی dotconnector و chatgptbrowseragent و Build باینری Linux Browser Agent: PASS. باینری به هیچ حساب واقعی متصل نشد.
- OpenCode Node: ۱۱/۱۱ PASS و Typecheck PASS؛ سه ابزار واقعی SDK و HTTP loopback با fixture و JSON متناقض، نه اتصال زنده.
- Chromium واقعی با تمام درخواست‌های upstream مسدود یا fixture: ۳/۳ PASS؛ expression واقعی Go، composer zero-area/content-visibility hidden و CDP close asynchronous روی صفحه‌های ساختگی. ابتدا فرض نادرست «success یعنی نابودی فوری» عملاً FAIL شد؛ انتظار محدود و بررسی target ID اصلاح شد و آزمون نهایی پاس شد.
- Frontend با lockfile ثابت و pnpm 10.30.0 در workspace مستقل: Vitest چهار فایل، ۱۱/۱۱ PASS (دو component test، دو helper test، چهار API test، سه i18n test). Vite خود component Vue تغییرکرده را compile و mount کرد. هدف این تست‌ها invalidation و قرارداد UI است، نه پذیرش واقعی ChatGPT.

### بازتولید اجرای هدفمند

از `backend`، DSN فقط برای PostgreSQL آزمایشی خالی با نام `dot_connector_test` روی loopback تعریف شود. در محیط با RAM کافی، اول دستور عادی را اجرا کنید. در صورت محدودیت Compile فایل‌های تست نامرتبط، overlay زیر تنها آن فایل‌ها را در همین فرایند تست حذف می‌کند:

```bash
go test -p 1 -count=1 -run '^TestDotUI|^TestDotGateway|^TestBrowserAgentRouteScope|^TestOpsSystemLogSink_ShouldIndex' \
 ./internal/service ./internal/handler ./internal/server/routes ./internal/server/middleware

# ساخت overlay موقت (فقط حذف تست‌های خارج از اسکوپ)
python3 - <<'PY'
from pathlib import Path
import json
keep = {
  'service': {'browser_agent_dot_ui_test.go', 'dot_gateway_grant_test.go',
              'chatgpt_browser_agent_test.go', 'ops_system_log_sink_test.go',
              'ops_repo_mock_test.go'},
  'handler': {'dot_gateway_test.go'},
  'server/routes': {'gateway_test.go'},
  'server/middleware': {'browser_agent_policy_test.go'},
}
replacement = {}
for folder, names in keep.items():
    for path in (Path('internal') / folder).glob('*_test.go'):
        if path.name not in names:
            replacement[str(path.resolve())] = ''
Path('/tmp/dot-audit-overlay.json').write_text(json.dumps({'Replace': replacement}))
PY
go test -overlay=/tmp/dot-audit-overlay.json -p 1 -count=1 \
 -run '^TestDotUI|^TestDotGateway|^TestBrowserAgentRouteScope|^TestOpsSystemLogSink_ShouldIndex' \
 ./internal/service ./internal/handler ./internal/server/routes ./internal/server/middleware
```

در بررسی مجدد پس از اصلاح، نقص‌های شناخته‌شده در مسیرهای محلی فوق دوباره بازتولید نشدند. هیچ تضمین ریاضی برای همهٔ مسیرهای فرضی و هیچ تأیید ۱۰۰٪ برای قابلیت‌های mount‌نشده صادر نمی‌شود.

Typecheck کامل frontend با `vue-tsc --noEmit` در همان workspace مستقل: **PASS**. اجرای اولیه همزمان با کامپایل بزرگ Go به‌علت حافظه kill شده بود؛ اجرای نهایی مستقل با خروج ۰ جایگزین آن شد.

Production bundle کامل frontend تأیید نشد: بار اول workspace کپی‌شده فایل‌های sibling `docs/legal` را نداشت (مشکل محیط آزمایش، نه نقص repo)؛ پس از کپی دو فایل دقیق از همان HEAD، Vite 1117 module را transform کرد و process با کد 137 به‌علت محدودیت حافظه متوقف شد. Typecheck کامل مستقل PASS است، ولی Build جامع را PASS ثبت نمی‌کنیم. Build کامل Gateway binary نیز جزو شواهد این دور نیست؛ کد production service/handler/routes/middleware برای آزمون‌های هدفمند compile شده است.
