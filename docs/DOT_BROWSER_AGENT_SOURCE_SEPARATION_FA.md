# ممیزی تفکیک احراز هویت از ارتباط Dot — مرحله تحقیق

> آخرین مرجع ممیزی دوسویه ۱۶ الزام: [گزارش نهایی و ماتریس ۵۸ ردیفی](DOT_CONNECTOR_REQUIREMENT_AUDIT_FINAL_FA.md) و [CSV](DOT_CONNECTOR_REQUIREMENT_TRACE.csv). بخش‌های محلی recovery، read admission، approval journal و file/task evidence تکمیل شده‌اند؛ مسیرهای upstream واقعی همچنان غیرفعال هستند.

> آخرین وضعیت توسعه و پذیرش: [بازممیزی و ماتریس PR7](DOT_CONNECTOR_ACCEPTANCE_REAUDIT_FA.md). فقط Browser Agent موجود؛ OAuth/Hermes، MCP سفارشی، احراز هویت موازی و fallback وارد نشده‌اند. تکمیل زندهٔ ۱۶ معیار احراز نشده است.

تاریخ: 2026-12-22. دامنه: مطالعه استاتیک مسیرهای مرتبط با Dot در Agent Tincan و Beeper و تطبیق با Browser Agent فعلی. این سند مکمل DOT_CONNECTOR_AUTH_RESEARCH_FA.md است؛ جایگزین آن نیست. هیچ کد اجرایی منتقل یا اجرا نشده است.

## ۱. مبانی ثابت و منابع

| ریپو | Commit بررسی‌شده | مجوز فایل LICENSE |
|---|---|---|
| [Agent Tincan](https://github.com/mvanhorn/agent-tincan/tree/e71638d20cde9e94a9c77b7dbb35cf83c23499b1) | e71638d20cde9e94a9c77b7dbb35cf83c23499b1 | MIT |
| [Beeper](https://github.com/beeper/chatgpt-dots/tree/99a7e1d463cb3c085724a76e57cd207b110818c9) | 99a7e1d463cb3c085724a76e57cd207b110818c9 | AGPL-3.0 |
| [Sub2API+](https://github.com/Adiuse/sub2api-/tree/a808bfac65d1466d273262198cb84bf9098a6ad8) | a808bfac65d1466d273262198cb84bf9098a6ad8 | LGPL-3.0 |

درخت کامل هر سه نسخه بررسی شد؛ خواندن محتوای فایل‌ها و توابع روی مسیرهای مرتبط متمرکز بود، نه کل 934/56/5140 فایل. ارجاعات خطی بر همین commitها مبتنی‌اند. نام توابع و تست‌ها و رفتارهای استاتیک شاهد هستند، نه ادعای اجرای موفق.

## ۲. الزام غیرقابل تغییر

ورود واقعی کاربر در مرورگر اختصاصی موجود، pairing و تأیید هویت حساب در PR #4، account pin و مسیر احراز هویت PR #6 حفظ می‌شوند. ورود Codex/Hermes، دریافت و ذخیره session token در Gateway، واردکردن حساب در Beeper، نصب افزونه Tincan در محیط عملیاتی و Custom MCP OpenAI جزو پیش‌نیازهای PoC نیستند. هیچ fallback بین حساب‌ها، بین Browser Agent و OAuth، یا بین Dot و GPT مجاز نیست. دسترسی با حساب خود کاربر و مطابق مجوزهای محصول؛ خطای دسترسی، CAPTCHA، محدودیت مصرف و درخواست ورود مجدد باید متوقف‌کننده باشند، نه دور زده شوند.

## ۳. Agent Tincan — تفکیک مسئولیت

### ۳.۱ مسیرها و توابع منتخب

| فایل مبدأ | تابع / محدوده | تصمیم |
|---|---|---|
| [extension/ops.js](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/ops.js#L1027-L1034) | chatgptAuth | ورود جدید ندارد؛ اعتبار نشست را در worker مرورگر مصرف می‌کند. جایگزین با context احراز هویت Browser Agent؛ هیچ داده احراز هویت از مرورگر خارج نشود. |
| [extension/ops.js](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/ops.js#L1105-L1174) | dotRecord, dotRoom, dotNotPaused, dotFeed, dotHooks | مطالعه قرارداد کشف، بررسی هویت اتاق، pause و تأیید ارسال؛ تطبیق با عملیات ثابت و محدود Browser Agent. |
| [extension/ops.js](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/ops.js#L1685-L1735) | dots.detail, dots.primary, dots.send | مرجع discovery/read/send؛ cache باید به scope حساب و نسل اتصال بسته شود. |
| [extension/ops.js](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/ops.js#L707-L727) | dotItems | مدل پیام، حذف پیام‌های deleted، محدودکردن خروجی و اعتبارسنجی اولیه. |
| [extension/send.js](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/extension/send.js#L946-L1190) | createSender / run / hooks | ارسال از UI در تب اختصاصی و کنترل قبل از ارسال؛ از CDP و تب کنترل‌شده خودمان استفاده شود. |
| [internal/history/dots.go](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/internal/history/dots.go#L80-L152) | DotFeed, DotMessage, ParseDotFeed | مرجع مدل داده و parser مستقل از ورود؛ تشخیص قطعی فرستنده Dot باید علاوه بر owner با عضویت تأییدشده انجام شود. |
| [internal/history/dots.go](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/internal/history/dots.go#L152-L262) | feedNodes, dotRun, parseFeedDetail | گروه‌بندی چند پیام و توقف در پیام بعدی مالک؛ معیار تکمیل صرفاً heuristic است. |
| [internal/history/web_poll.go](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/internal/history/web_poll.go#L130-L259) | stableRule, waitReply | polling محدود، backoff و ارتباط پاسخ با پیام ارسال‌شده؛ کد وابسته به WebAgent است و نباید عیناً import شود. |
| [internal/history/web_journal.go](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/internal/history/web_journal.go) | webJournal, journalStrict, unjournal | ثبت پایدار قبل از ارسال و reconciliation پس از خطای مبهم. |
| [internal/history/dots_out.go](https://github.com/mvanhorn/agent-tincan/blob/e71638d20cde9e94a9c77b7dbb35cf83c23499b1/internal/history/dots_out.go) | parseDotAsk, dotAskRef, noteGap, dotWork, reconcileAsk, sendAllowlist | فقط مرجع ارتباط ورودی دوسویه و dedup؛ اجرای دستور داخل متن باید منوط به اجازه صریح باشد. |

### ۳.۲ مرز احراز هویت و انتقال

Tincan دارای Chrome extension، native messaging host، Tailscale relay و WebAgent است. این زیرساخت برای خودش کاربرد دارد؛ برای ما تکرار CDP، پروفایل اختصاصی، WSS pairing و Gateway موجود است و منتقل نمی‌شود. بخش احراز هویت worker در همان نشست کاربر انجام می‌شود اما تطبیق آن با CDP خودمان هنوز تست زنده نشده است. ارسال در Tincan از composer رسمی مرورگر و با کنترل تب انجام می‌شود، نه از مدل GPT جایگزین. خواندن feed محدود است و پایان پاسخ را از سکون چند نمونه استنباط می‌کند؛ سکون نه نشانه قطعی پایان کار طولانی است، نه اجازه ارسال دوباره.

### ۳.۳ نقاط ضعف و مثال نقض

- 32 پیام اخیر ممکن است پس از قطعی یا حجم زیاد کافی نباشد؛ اگر پیام مبنا حذف شد یا از پنجره خارج شد، gap را گزارش کنیم نه پاسخ ساختگی.
- متن برابر در دو پیام یا ارسال دستی هم‌زمان می‌تواند تطبیق صرفاً متنی را مبهم کند. ارسال را در هر اتاق سریالی کنیم؛ ID، زمان، مالکیت و journal لازم‌اند. در ابهام وضعیت UNKNOWN و بررسی دستی.
- تغییر Dot، pause، redirect به صفحه خانه یا ورود، draft کاربر و بسته شدن تب در هر لحظه باید باعث توقف شوند. تب‌های کاربر دستکاری نشوند.
- مرز 8 دقیقه انتظار Tincan و 3 poll در 45 ثانیه به معنای پایان قطعی وظیفه نیست؛ انتظار طولانی را به job غیرهم‌زمان جدا کنیم.
- Tincan برای Dot فقط تعداد attachment را در feed خروجی می‌دهد؛ دسترسی کامل فایل از این مسیر اثبات نشده است.
- انتقال MIT مشروط به نگهداری متن مجوز/حقوق مؤلف و بررسی وابستگی‌هاست.

## ۴. Beeper — تفکیک مسئولیت

| فایل مبدأ | تابع / محدوده | تصمیم |
|---|---|---|
| [pkg/connector/login.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/login.go#L98-L153) | GetLoginFlows, StartWithParams, SubmitCookies | رد برای انتقال؛ مدل ورود و تحویل credentials مستقل است. |
| [pkg/connector/credentials.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/credentials.go) | readCredentials, validateCredentials, writeCredentials, removeCredentials | رد؛ ذخیره/مدیریت credentials در Gateway یا connector جدید ممنوع. |
| [pkg/chatgpt/client.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/client.go#L267-L414) | New, do, doAt, ensureAccessToken, refreshAccessToken, attempt, request | رد به‌عنوان transport مستقیم؛ RoundTripper قابل تزریق است ولی Client به credentials وابسته است. تغییر RoundTripper به‌تنهایی کافی نیست. |
| [pkg/chatgpt/client.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/client.go#L523-L641) | Discover, Verify, LoadLatest, Messages, MessagesBefore, Send | مرجع مفهومی کشف، تأیید room/member، cursor و هویت پاسخ ارسال. بازطراحی مستقل بدون کپی سورس AGPL. |
| [pkg/chatgpt/signals.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/signals.go#L131-L225) | StreamSignals | معماری اعلان و resync، محدودیت فریم و فیلتر اتاق؛ اتصال browser-origin باید جداگانه احراز شود. نه انتقال URL نشست/credential به Gateway. |
| [pkg/connector/signals.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/signals.go) | streamSignals, requestSync, requestRefresh | رویداد فقط محرک sync؛ منبع حقیقت feed تأییدشده. |
| [pkg/connector/client.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/client.go#L313-L400) | serve | هم‌زیستی polling، stream و بازیابی، backoff. Matrix/proxy منتقل نشود. |
| [pkg/connector/client.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/client.go#L744-L981) | advanceCursor, poll | cursor پایدار و reconciliation؛ طراحی DB بومی با transaction و scope کامل. |
| [pkg/connector/client.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/client.go#L1328-L1599) | HandleMatrixMessage, findRequest, expireUncertainSend | مرجع idempotency و تحویل نامطمئن؛ Matrix-specific state رد. هیچ تکرار blind ارسال. |
| [pkg/connector/backfill.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/connector/backfill.go) | fetchHistoryPage, orderHistoryMessages, backwardPageCursor | مرجع pagination و ترتیب پایدار؛ بدون اتصال Matrix. |
| [pkg/chatgpt/thread.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/thread.go#L14-L103) | checkTaskRef, Thread, Terminal | مرجع مدل وضعیت؛ عملیات روی host دیگری و وابسته به اثبات attachment معتبر است؛ خارج از قرارداد فعلی Browser Agent. |
| [pkg/chatgpt/thread.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/thread.go#L103-L303) | TaskTurns, taskTurnItems | مرجع مفهومی استخراج نتایج؛ مجوز و schema زنده هنوز احراز نشده. |
| [pkg/chatgpt/media.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/media.go), [download.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/download.go) | Upload, DownloadAttachment | مرجع مدیریت attachment؛ قرارداد و مجوز جدا، بررسی محدودیت نوع/حجم/origin و عدم نشت credentials. |
| [pkg/chatgpt/elicitation.go](https://github.com/beeper/chatgpt-dots/blob/99a7e1d463cb3c085724a76e57cd207b110818c9/pkg/chatgpt/elicitation.go) | ReadElicitation, RespondElicitation, RespondElicitationChoice | مرجع ساختار approval؛ هیچ تأیید خودکار و هیچ تغییر سطح مجوز بدون تصمیم کاربر. |

Beeper برخلاف Tincan یک HTTP client مستقل، ذخیره اعتبار، refresh و WebSocket مستقل دارد. قابلیت ارتباطی آن کاملاً مستقل از auth نیست: همه متدهای شبکه به Client.do/doAt و Identity و verified room map وابسته‌اند. تفکیک عملی مستلزم طراحی جدید transport با عملیات محدود در Browser Agent است؛ نه فقط تعویض یک header یا وارد کردن package. در این فاز رفتار، invariant و معماری برای انتقال فنی بررسی می‌شوند؛ دلیل جداسازی، وابستگی transport به auth مستقل و نبود قرارداد تأییدشده برای Browser Agent است. مسائل توزیع و مجوز مستقل از تصمیم فنی هستند.

### مثال نقض

- شناسه یک اتاق معتبر به‌تنهایی اثبات مالکیت نیست؛ باید به حساب/پروفایل/نسل نشست و Dot/member تأییدشده گره بخورد.
- ارسال موفق upstream اما قطع قبل از پاسخ: تلاش مجدد کور ممنوع؛ وضعیت نامطمئن و reconciliation.
- رویداد WebSocket تکراری، نامرتب یا از اتاق دیگری: بدون تأیید scope و خواندن feed هیچ عمل یا تغییر cursor انجام نشود.
- task id ورودی از OpenCode بدون attachment واقعی همان اتاق پذیرفته نشود.
- انقضای نشست یا تغییر هویت: توقف؛ refresh مستقل Beeper یا fallback OAuth وارد نشود.

## ۵. تطبیق با کد خودمان

| فایل / تابع موجود | نتیجه |
|---|---|
| [agent.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/pkg/chatgptbrowseragent/agent.go#L454-L621) | createPageTarget, ensureChatGPTOrigin: CDP و مرورگر موجود؛ تب مستقل Dot باید به‌طور مشخص و محدود افزوده شود. |
| [agent.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/pkg/chatgptbrowseragent/agent.go#L659-L967) | fetch, createAgentExecutionContext, fetchExpression: اجرای fixed same-origin با credentials include و redirect error؛ خروجی identity پاک‌سازی می‌شود. هیچ API عمومی برای script/path/header دلخواه ایجاد نشود. |
| [operations.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/pkg/chatgptbrowseragent/operations.go#L20-L227) | OperationID، قرارداد ثابت method/path/header. Dot در allowlist نیست؛ عملیات جدید typed و محدود لازم دارد. |
| [operations.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/pkg/chatgptbrowseragent/operations.go#L228-L403) | Execute، VerifyIdentity، ConfirmIdentityBinding؛ احراز scope، هویت و مدیریت خطای 401/403 باید عیناً حفظ شوند. |
| [remote.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/pkg/chatgptbrowseragent/remote.go) | BindingProtocol=5، remote frame scope، reconnect و proof؛ قرارداد عملیات Dot نیازمند پذیرش نسخه‌ای و آزمون دو طرف است. WSS موجود Gateway↔Agent با WSS رویداد Dot یکی نیست. |
| [browser_agent_policy.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/service/browser_agent_policy.go) و [chatgpt_browser_agent.go](https://github.com/Adiuse/sub2api-/blob/a808bfac65d1466d273262198cb84bf9098a6ad8/backend/internal/service/chatgpt_browser_agent.go) | policy/pin و مدیریت اتصال قابل استفاده؛ به Dot اجازه تغییر حساب داده نشود. |

شکاف تعیین‌کننده: نشست معتبر و same-origin fetch موجود، به‌تنهایی اثبات دسترسی به عملیات Dot نیست. Tincan از auth داخلی worker برای درخواست‌های خواندن استفاده می‌کند و Beeper از credentials مستقل. PoC باید احراز کند که عملیات مجاز Dot در context مرورگر خودمان انجام می‌شوند و هیچ اعتبار محرمانه‌ای از آن خارج نمی‌شود. در صورت عدم امکان یا عدم مجوز، قابلیت غیرفعال بماند. نیازمندی host متفاوت برای وظایف و socket مستقل برای events با قرارداد فعلی ناسازگار است؛ اینها فاز جدا و نه تغییر باز same-origin policy هستند.

## ۶. قرارداد مفهومی برای مرحله بعد (پیشنهاد، هنوز اجرا نشده)

- Discovery: ورودی فقط scope تأییدشده؛ خروجی DotRef شامل شناسه‌ها و availability غیرمحرمانه.
- Read: فقط DotRef به‌دست‌آمده و cursor محدود؛ خروجی پیام‌های تایپ‌دار و نشانه وجود gap.
- Send: DotRef، شناسه درخواست محلی، متن محدود و approval صریح. نتیجه accepted/unknown/rejected؛ accepted صرفاً تأیید ثبت پیام است نه پایان وظیفه.
- Event: اعلان غیرمحرمانه و محدود به scope؛ در صورت عدم دسترسی مجاز به events، polling محدود با backoff.
- Task/Media/Approval: عملیات اختیاری و جدا پس از احراز دسترسی، schema و مالکیت؛ در PoC اولیه خاموش.

Scope کلید همه cacheها، journalها و رویدادها: حساب داخلی + پروفایل + هویت تأییدشده + نسل اتصال + Dot/room. داده ورودی از OpenCode هیچ‌گاه تعیین‌کننده هویت حساب نیست. جداسازی خواندن از عمل نوشتن، feature flag خاموش پیش‌فرض، جلوگیری از اجرای پیام‌های قدیمی، ثبت لاگ بدون اسرار، و stop on unauthorized الزامی.

## ۷. ماتریس شواهد و تست‌های قابل بازطراحی

| موضوع | شاهد مبدأ | معیار پذیرش بومی | وضعیت |
|---|---|---|---|
| discovery / schema | Tincan extension/test/ops.test.js:1385–1409؛ Beeper Discover/Verify | نبود Dot، schema ناقص، owner mismatch و حساب دوم رد | STATIC CANDIDATE |
| send UI | Tincan extension/test/send.test.js:1565–1744 | draft دست نخورده، redirect/pause رد، ID پاسخ تأییدشده، تنها تب خودمان بسته شود | STATIC CANDIDATE |
| reply grouping | Tincan internal/history/dots_test.go:37–134,363–537 | پاسخ چندبخشی، پیام دستی بعدی، timeout؛ عدم ادعای completion | STATIC CANDIDATE |
| dedup/recovery | Tincan internal/history/dots_out_test.go:192,731,762,800,936,1002,1194؛ Beeper findRequest/poll | قطع پس از ارسال، restart، race، cursor gap، عدم تکرار | STATIC CANDIDATE |
| history | Beeper MessagesBefore/fetchHistoryPage | صفحه‌های مرتب، ID تکراری، gap قابل تشخیص | STATIC CANDIDATE |
| event | Beeper StreamSignals/serve | reconnect/resync و رویداد از room دیگر رد | EVIDENCE GAP: browser transport |
| task | Beeper checkTaskRef/Thread/TaskTurns | status واقعی و تعلق attachment، رد شناسه دلخواه | EVIDENCE GAP: host authorization |
| file | Beeper Upload/DownloadAttachment؛ Sub2API media_contract | کنترل origin/size/type/ownership؛ عدم نشت اعتبار | EVIDENCE GAP: Dot contract |
| approval | Beeper confirmations_test.go:35,170؛ Tincan policy/dot tests | تصمیم صریح کاربر، مالکیت و replay؛ هیچ auto-approval | STATIC CANDIDATE |
| native auth | Sub2API identity_binding_test.go, remote_scope_test.go, contract_operations_test.go | همان Browser Agent بدون Codex/Auth جدید و بدون credentials export؛ دو حساب واقعی | EVIDENCE GAP: live |

هیچ تستی در این فاز اجرا نشده است. STATIC CANDIDATE معادل PASS نیست؛ EVIDENCE GAP تا آزمون مجاز زنده یا شواهد قطعی بسته نمی‌شود.

## ۸. تصمیم

۱. Agent Tincan مرجع اصلی PoC کشف، خواندن و ارسال UI است. ۲. Beeper فقط مرجع تکمیلی مستقل برای cursor، recovery، رویداد و مدل task/media است. ۳. سیستم auth هر دو ریپو کنار گذاشته می‌شود و Browser Agent فعلی مرجع انحصاری است. ۴. OpenAI Dot Adapter/Codex OAuth از دامنه این مرحله خارج است. ۵. ابتدا discovery و خواندن غیرمخرب، سپس ارسال یک پیام تأییدشده با حساب آزمایشی Plus. هیچ قابلیت عملیاتی جدید یا ادعای سازگاری زنده در این سند وجود ندارد. انتقال کد اجرایی و ساخت Test Harness متعلق به مرحله بعد است؛ PR #7 همچنان Draft و صرفاً مستنداتی است.

## به‌روزرسانی مرحله توسعه

[سند مرکزی وضعیت و آزمون](DOT_CONNECTOR_IMPLEMENTATION_FA.md) مرجع وضعیت جدید است. Journal داخلی و backoff مستقل پیاده شده‌اند؛ Browser Agent و allowlist/WSS قبلی بدون تغییر باقی مانده‌اند. هیچ عملیات خصوصی upstream یا استخراج credential وارد نشده؛ سایر قابلیت‌های Dot هنوز نیازمند transport مجاز هستند. هیچ mock به‌عنوان اتصال عملیاتی پذیرفته نشده است.
