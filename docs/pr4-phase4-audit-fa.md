# ممیزی فاز چهارم PR4
بازبینی پس از اصلاحات بر مبنای سند ارسالی و نسخه پایه 1c82506d. شماره‌ها به خط سند اشاره دارند. ایستا یعنی مسیر کد بررسی شده و اجرای آزمون تأیید نشده است. نام تست‌های Go بدون پیشوند Test آمده است. S1 تا S4 سناریوهای [راهنما](chatgpt-browser-agent.md) هستند. فقط آزمون Python یعنی AgentService در این ممیزی اجرا شده است.

فایل‌های مرجع در backend/internal/pkg/chatgptbrowseragent شامل supervisor.go، remote.go، agent.go، lock_windows.go، lock_darwin.go و media_contract.go هستند. کنترل Gateway در backend/internal/service شامل wire.go، browser_agent_singleton.go، chatgpt_browser_agent.go، browser_agent_content.go و chatgpt_web_{transport,responses}.go است. مدیریت دسکتاپ در scripts/browser-agent-service.py و برنامه ساخت در .github/workflows/browser-agent-platforms.yml است.

بند ۱۰ با چند ورودی و مالک منتخب WSS و بند ۱۶ با پیوست اختیاری V2 به‌روز شده‌اند. نتیجه Node مربوط به مرورگر شبیه‌سازی‌شده است.

|بند|خط|الزام|Producer|Binding|Validator|Acceptance|تست یا سناریو|نتیجه|
|---|---|---|---|---|---|---|---|---|
|9.1|305|طراحی Remote Multi-Profile Supervisor.|--profile|RunRemoteProfiles|localProfileConfigs|superviseRemote|RemoteProfileIsolation|ایستا|
|9.2|306|مدیریت مستقل هر Profile.|Config|goroutine|نام یکتا|نتیجه مستقل|RemoteProfileIsolation|ایستا|
|9.3|307|ایجاد اتصال WSS برای هر Profile یا یک پروتکل چندپروفایلی امن.|RunRemote|runRemoteSession|hello و proof|WSS مجزا|RemoteRecoveryAndRevocation|ایستا|
|9.4|308|نگهداری Credential مستقل برای هر Profile.|saveRemoteCredential|defaultRemoteTokenFile|restoreProfile|رد اشتراک توکن|RestoreBoundLaunchSettings|ایستا|
|9.5|309|نگهداری Identity مستقل.|ConfirmIdentityBinding|ready|consumeReady|activateIdentity|ReadyBoundToCurrentChallenge|ایستا|
|9.6|310|جلوگیری از تداخل Sessionها.|request و cancel|AgentID و AccountID و ProfileID|runRemoteSession|رد محدوده متفاوت|S1|اجرای هم‌زمان باز|
|9.7|311|مدیریت Crash مستقل پروفایل‌ها.|agent.done|errRemoteBrowserExited|ctx|شروع مجدد همان مرورگر|S1|ایستا|
|9.8|312|مدیریت روشن و خاموش‌شدن پروفایل‌ها.|فایل pause|ControlDir|profilePaused|تخلیه و ازسرگیری|S1|اجرای واقعی باز|
|9.9|313|تعریف محدودیت منابع برای هر پروفایل.|پروفایل و درخواست|requestSlots|سقف ۸ و ۴ و timeout|رد ظرفیت اضافه|RemoteProfileIsolation و S1|محدودیت منطقی|
|9.10|314|تعریف سیاست توقف پروفایل‌های بدون استفاده.|idle-timeout|heartbeat|idleDue|errIdle|RemoteProfileIsolation|ایستا|
|9.11|315|تست درخواست هم‌زمان از چند حساب.|دو نام|superviseRemote|استقلال اجرای دو تابع|بررسی هم‌زمانی حساب‌ها|RemoteProfileIsolation و S1|فقط شبیه‌سازی|
|10.1|331|طراحی Distributed Agent Registry.|publishRegistryNode|نشست PostgreSQL|BrowserOwner|شناسایی مالک همه نشست‌ها|BrowserAgentClusterLeaseRouting|ایستا|
|10.2|332|طراحی Session Ownership.|acquireBrowserRegistry|sql.Conn|pg_try_advisory_lock|فقط یک مالک WSS|BrowserClusterPostgresTakeover|اجرای PostgreSQL باز|
|10.3|333|تعریف ارتباط بین Gatewayها.|parseBrowserCluster|BROWSER_AGENT_PEERS|HTTPS و شناسه مجاز|BrowserClusterIngress|BrowserAgentClusterLeaseRouting|ایستا|
|10.4|334|استفاده از Message Broker یا سازوکار معادل برای Dispatch.|browserClusterRequest|BrowserOwner|مسیر و هدر|ReverseProxy|BrowserClusterRoutes|انتقال زنده باز|
|10.5|335|تعریف Lease توزیع‌شده.|monitorBrowserRegistry|pg_locks|ownsBrowserRegistry|fenceOwnership|BrowserClusterPostgresTakeover و S2|ایستا|
|10.6|336|مدیریت انتقال درخواست به Gateway مالک Session.|BrowserClusterIngress|نشانی مالک|کنترل حلقه و Origin|ارسال WSS و SSE|BrowserConcurrentPeerRelay و S2|اجرای شبکه باز|
|10.7|337|مدیریت Failover.|monitorBrowserRegistry|انتخاب دوره‌ای|ReconcileStartup|publishOwnership|BrowserClusterPostgresTakeover|اجرای PostgreSQL باز|
|10.8|338|جلوگیری از انتخاب هم‌زمان یک Agent توسط چند Gateway.|beginOwnershipUse|ownerLost|منع تغییر در پیرو|پذیرش فقط در مالک|BrowserClusterPostgresTakeover|ایستا|
|10.9|339|مدیریت قطع Gateway مالک.|fenceOwnership|ownerCancel|ownerUsers.Wait|اتصال و Ready مجدد|BrowserAgentPostgresTransportOutageAndGatewayRestart و S2|اجرای قطع واقعی باز|
|10.10|340|تست درخواست‌های هم‌زمان در چند Replica.|دو نمونهٔ سرویس|BrowserOwner|۳۲ خواندن هم‌زمان|مالک واحد و انتقال پس از توقف|BrowserClusterPostgresTakeover و S2|بار کامل شبکه باز|
|11.1|356|طراحی Browser Launcher برای Windows.|Config.Browser|findBrowser|LookPath|exec.Command|S3 و workflow|اجرای Windows باز|
|11.2|357|طراحی Browser Launcher برای macOS.|Config.Browser|Applications|LookPath|exec.Command|S3 و workflow|اجرای macOS باز|
|11.3|358|تشخیص مرورگر نصب‌شده.|نام مرورگر|browserCommands|findBrowser|مسیر یا خطا|S3|ایستا|
|11.4|359|مدیریت مسیر پروفایل‌ها.|UserConfigDir|ensureProfileDir|Lstat|پوشه مستقل|EnsureProfileDirIsPrivateAndIsolated|ایستا|
|11.5|360|مدیریت CDP.|browserArgs|DevToolsActivePort|readDevToolsPort|اتصال loopback|ReadDevToolsPort|ایستا|
|11.6|361|مدیریت Lock فایل‌ها.|agent.lock|acquireProfileLock|Flock یا CreateFile|مالک یکتا|ProfileLockIsExclusiveAndReleased|ایستا|
|11.7|362|مدیریت مجوز فایل‌های Credential.|device.json|credentialBytes|DPAPI یا privateMode|loadRemoteCredential|RemoteCredentialIsPrivateAndProfileScoped|ایستا|
|11.8|363|مدیریت Signal و Shutdown متناسب با سیستم‌عامل.|Signal یا stop-file|NotifyContext|ctx.Done|Close|S3|عملی باز|
|11.9|364|نصب و حذف Agent به‌صورت سرویس.|install و remove|service|اعتبارسنجی آرگومان|مدیر سرویس بومی|AgentService|تولید تنظیمات پاس|
|11.10|365|تست Upgrade.|upgrade|--version|بررسی باینری|تعویض کنترل‌شده|S3|ارتقای واقعی باز|
|11.11|366|تست Reconnect.|runRemoteReconnectLoop|credential|challenge|اتصال مجدد|RemoteRecoveryAndRevocation|ایستا|
|11.12|367|تست Revoke.|revoke|محدوده نشست|eraseRemoteCredential|حذف فقط فایل منطبق|RemoteRecoveryAndRevocation|ایستا|
|11.13|368|تست Crash Recovery.|اتمام مرورگر|agent.done|ctx|RunRemote|S3|بازیابی واقعی باز|
|14.1|426|نصب سرویس پس‌زمینه.|install|service|اعتبارسنجی ورودی|نصب کاربری|AgentService|فقط تولید پیکربندی پاس|
|14.2|427|اجرای خودکار پس از روشن‌شدن سیستم.|ورود گرافیکی|systemd و launchd و Task Scheduler|نشست کاربر|اجرای Agent|S3|پیش از ورود اجرا نمی‌شود|
|14.3|428|توقف کنترل‌شده.|stop-file یا Signal|context|لغو عملیات|Close|S3|ایستا|
|14.4|429|Upgrade خودکار یا کنترل‌شده.|upgrade|مسیر نسخه جدید|--version|نصب کنترل‌شده|S3|عملی باز|
|14.5|430|نمایش نسخه Agent.|buildVersion|ldflags|--version|چاپ شناسه|workflow|اجرای build باز|
|14.6|431|نمایش سلامت مرورگر.|Start|log و profile_offline|agent.done|وضعیت مرورگر|S1|ایستا|
|14.7|432|نمایش سلامت Profile.|profileID|Status|lease|پنل و گزارش محلی|S1|ایستا|
|14.8|433|مدیریت Crash.|مرورگر بسته|errRemoteBrowserExited|ctx|تلاش مجدد|S1|ایستا|
|14.9|434|بازیابی خودکار.|مدیر سیستم|Restart|خطای پردازه|راه‌اندازی مجدد|S3|عملی باز|
|14.10|435|مدیریت Idle Profile.|idle-timeout|last|idleDue|توقف اختیاری|RemoteProfileIsolation|ایستا|
|14.11|436|جلوگیری از توقف پروفایل دارای درخواست فعال.|درخواست|requestsMu|len(requests)|تعویق توقف idle|RemoteProfileIsolation|ایستا|
|14.12|437|بررسی Readiness پیش از ورود به Account Pool.|ready|consumeReady|activateIdentity و lease|IsAvailable|ReadyBoundToCurrentChallenge|ایستا|
|16.1|486|طراحی Contract V2.|browserTurn|BindMediaTurn|validateMediaTurn|Agent.Execute|BoundMediaTurn|ایستا|
|16.2|487|تعریف Operation مستقل برای هر قابلیت.|MultimodalV2|ImageInputV2 و FileUploadV2|عملیات مجاز|آپلود ورودی و پاسخ متنی|BoundMediaTurn و contract.mjs|تولید رسانه غیرفعال|
|16.3|488|طراحی انتقال امن فایل از Agent.|session.execute|MediaScope|SHA-256 و مقصد HTTPS|create و PUT و complete و status|contract.mjs|موفق در شبیه‌ساز Node|
|16.4|489|تعیین سقف حجم فایل.|ValidateMessages|browserTurn|۱۰ فایل و مجموع ۸ MiB|رد مازاد|MediaContract|ایستا|
|16.5|490|مدیریت MIME Type.|MediaManifest|MIME|تشخیص تصویر یا UTF-8|رد تناقض|MediaContract|ایستا|
|16.6|491|اعتبارسنجی نوع فایل.|validateMediaTurn|MediaManifest.Stream|رمزگشایی کامل PNG و JPEG|رد تصویر ناقص|MediaContractDecodesImageBeforeEmission|ایستا|
|16.7|492|مدیریت Cancellation.|ctx|requestID|ctx.Err و AbortController|قطع بدون ارسال مجدد|MediaContract و S4|لغو زنده باز|
|16.8|493|مدیریت فایل‌های موقت.|MediaFile|حافظه محدود|clear و fill|بدون فایل موقت محلی|BoundMediaTurn و S4|بررسی ایستا|
|16.9|494|جلوگیری از دسترسی به فایل‌های خارج از محدوده مجاز.|decodeTurn|MediaScope|رد مسیر و شناسه خارجی|پیوست در همان درخواست|BoundMediaTurn|ایستا|
|16.10|495|طراحی Streaming برای خروجی‌های چندرسانه‌ای.|MediaManifest.Stream|offset|حد ۶۴ KiB|طراحی خروجی قطعه‌ای|MediaContract|پاسخ واقعی فقط متن|
|16.11|496|تست سازگاری با Gateway.|checkAgentContent|Chat و Responses|browserTurn|WSS و SSE|BrowserMediaChatAndResponses و contract.mjs و STAGING_MEDIA_V2|شبیه‌ساز مرورگر موفق، اتصال کامل باز|
|16.12|497|تست سازگاری با Open WebUI.|Open WebUI|هدر Web و گروه اختصاصی|فعال‌سازی دوطرفه|ورودی تصویر و فایل متنی|S4|اجرای زنده باز|
