# بازبینی دوم فاز ۳
شماره خط به متن ارسالی اشاره دارد. «ایستا» صرفاً ردیابی کد است. تنها Node اجرا شده است. A و B سناریوهای [راهنما](chatgpt-browser-agent.md) هستند. smoke آزمون اجرایی open-webui-smoke.mjs است. LaunchSettings آزمون Go و Node آزمون browser-profile.test.mjs است. موارد فاقد اجرای عملی، تأیید پذیرش محصول محسوب نمی‌شوند.

مسیر پنل از BrowserAgentPairingModal.vue و browserLaunch.ts به api/admin/accounts.ts و openai_gateway_browser_agent.go می‌رسد. کنترل اتصال در service/chatgpt_browser_agent.go و migration 260 است. اجرای محلی در cmd/chatgpt-browser-agent/main.go و pkg/chatgptbrowseragent/{agent,remote}.go انجام می‌شود.

|بند|خط|الزام|Producer|Binding|Validator|Acceptance|تست یا سناریو|نتیجه|
|---|---|---|---|---|---|---|---|---|
|7.1|257|تعیین قطعی مدل افزودن حساب.|AccountsView.vue|NewBrowserAccount|گروه فعال OpenAI و مدیر|ساخت browser_agent|BrowserIndependentPoolPairing|ایستا|
|7.2|258|مشخص‌کردن اینکه آیا ساخت حساب OAuth موجود الزامی است.|CreatePairing|browser_owner|browserPairingAllowed|پذیرش حساب مستقل و OAuth قدیمی|BrowserAgentIndependentAccount|ایستا|
|7.3|259|اگر خیر، طراحی مسیر ایجاد Account Pool Entry بدون OAuth.|NewBrowserAccount|account_groups|قفل تراکنش و نام یکتا|ثبت اتمی بدون توکن|BrowserIndependentPoolPairing|اجرای PostgreSQL باز|
|7.4|260|اتصال هویت شناسایی‌شده ChatGPT به Account جدید.|acceptIdentity|accountID و profile|ConfirmIdentity|Ready و رفع تعلیق|ReadyBoundToCurrentChallenge|ایستا|
|7.5|261|جلوگیری از ایجاد Account تکراری.|NewBrowserAccount|نام و شناسه مدیر|NOT EXISTS و uq_browser_agent_web_identity|رد نام یا هویت تکراری|BrowserIndependentPoolPairing و A3|اجرای هویت واقعی باز|
|7.6|262|افزودن جریان مستقل Login و Pairing.|AccountsView.vue|CreatePairing|مالک و کد یک‌بارمصرف|ServeConnection|BrowserAgentSecurePairing و A3|ایستا|
|7.7|263|نمایش وضعیت ورود و شناسایی هویت در پنل.|GetBrowserAgentStatus|agent و profile_id|ready و lease|statusLabel|A3|اجرای پنل باز|
|7.8|264|تست ایجاد حساب، لغو، ورود مجدد و Pairing.|CreatePairing|Revoke|کنترل مالک|تعلیق تا اتصال مجدد|BrowserIndependentPoolPairing و A3|ورود مجدد واقعی باز|
|8.1|278|مستندسازی `X-ChatGPT-Web-Models: true`.|اتصال B|X-ChatGPT-Web-Models|gateway.go|ChatGPTWebModels|catalog|ایستا|
|8.2|279|مستندسازی `X-ChatGPT-Web-Transport: true`.|اتصال B|X-ChatGPT-Web-Transport|openai_chat_completions.go|ForwardChatGPTWeb|unary|ایستا|
|8.3|280|مشخص‌کردن محل تنظیم Headerها در Open WebUI.|Connections|headers یا Nginx|بررسی هر دو مسیر|اعمال در اتصال ویژه|B|راهنما|
|8.4|281|مستندسازی آدرس API Base URL.|Base URL|/v1|HTTPS|دسترسی backend|smoke|راهنما|
|8.5|282|مستندسازی API Key و تنظیمات Group.|کلید گروه|apiKey.Group|filterChatGPTWebModelsForGroup|مدل‌های مجاز|FilterChatGPTWebModelsForGroupHonorsModelAllowlist|ایستا|
|8.6|283|مشخص‌کردن مسیرهای پشتیبانی‌شده.|مدل و پیام|routes/gateway.go|قابلیت Web|مدل و متن و SSE|smoke|ایستا|
|8.7|284|اعلام محدودیت Responses API.|Responses|ForwardChatGPTWebResponses|ValidateChatGPTWebResponsesContext|محدودیت متن Agent|ChatGPTWebResponsesTextContract|ایستا|
|8.8|285|بررسی سازگاری نسخه‌های Open WebUI.|سه نسخه|openai.py|مسیر headers و send_get_request|پراکسی اختصاصی|B|بررسی منبع|
|8.9|286|تست دریافت فهرست مدل‌ها.|GET models|catalog|status و data|شناسه مدل|smoke|نیازمند اجرا|
|8.10|287|تست ارسال پیام.|POST chat|messages|choices|متن غیرخالی|smoke|نیازمند اجرا|
|8.11|288|تست Streaming.|stream|SSE|delta و DONE|پایان جریان|smoke|نیازمند اجرا|
|8.12|289|تست نمایش خطاها.|بدون کلید|HTTP|401 یا 403|پیام UI|smoke و B|نمایش تأیید نشده|
|8.13|290|تست Cancellation.|Stop|AbortController|قطع جریان|لغو upstream|smoke و B|نیازمند اجرا|
|8.14|291|تست استفاده از چند حساب در Account Pool.|دو حساب|Group|کنترل شناسه انتخابی|تفکیک گفتگو|B|نیازمند اجرا|
|12.1|382|افزودن تنظیم User-Agent.|user_agent|--user-agent|normalizeConfig|launchArgs و CDP|Node و LaunchSettings|فرمان پاس|
|12.2|383|افزودن Locale.|locale|--locale|localePattern|lang و CDP|Node و LaunchSettings|فرمان پاس|
|12.3|384|افزودن Timezone.|timezone|--timezone|LoadLocation|TZ و CDP|Node و LaunchSettings|فرمان پاس|
|12.4|385|ذخیره تنظیمات مستقل برای هر Profile.|فرم|launch_settings|account_id و profile_id|ذخیره در binding|A4|نیازمند PostgreSQL|
|12.5|386|اعمال تنظیمات پیش از راه‌اندازی مرورگر.|Config|Start|normalizeConfig|launchArgs پیش از Start و CDP پیش از navigate|LaunchSettings|ایستا|
|12.6|387|تعریف مقدار پیش‌فرض Native Browser.|defaults|مقادیر خالی|validLaunch|بدون override|Node|پاس محلی|
|12.7|388|اعتبارسنجی ورودی‌ها.|فرم|LaunchSettings|validLaunch و Valid|رد مقدار نامعتبر|Node و LaunchSettings|پاس سمت پنل|
|12.8|389|نمایش تنظیمات فعال هر Profile.|Status|settings|مالک و نشست|نمایش تنظیمات ثبت شده|A4|ایستا|
|12.9|390|جلوگیری از تغییر ناخواسته تنظیمات پروفایل‌های دیگر.|تغییر پروفایل|watch و snapshot|برابری JSONB|رد تغییر در reconnect|Node و A4|پاس بخش فرمان|
|12.10|391|تست Restart و Persistence تنظیمات.|Status|launchCommand|برابری تنظیمات|فرمان راه‌اندازی مجدد|Node و A4|Restart واقعی باز|
|13.1|407|تعیین قرارداد دقیق Current و Dedicated.|LoginAction|BrowserSelection|mode|Current محلی و Dedicated راه دور|ChatGPTWebLoginAction|ایستا|
|13.2|408|اتصال انتخاب مرورگر به پروفایل واقعی Agent.|Agent.Config|hello.Settings|ServeConnection|تطبیق مرورگر و پروفایل|A4|ایستا|
|13.3|409|جلوگیری از نمایش Login موفق در پروفایلی که Agent به آن دسترسی ندارد.|هویت|issueBinding|ready و lease|active|ReadyBoundToCurrentChallenge|ایستا|
|13.4|410|غیرفعال‌کردن Current برای Remote Mode در صورت عدم امکان پشتیبانی واقعی.|فرم Agent|browser|browserCommands|رد current|Node|پاس سمت پنل|
|13.5|411|نمایش نام Profile فعال.|Status|profile_id|مالک|نام پروفایل|A4|ایستا|
|13.6|412|تست ورود و احراز هویت در هر دو حالت.|ورود|دو مسیر مستقل|تأیید هویت فقط در Agent|فعال شدن اختصاصی|ChatGPTWebLoginAction و A3|ورود واقعی باز|
|15.1|453|تعیین اینکه Proxy در سطح Account یا Profile مدیریت شود.|پروفایل|settings.proxy|Valid|تنظیم محلی|A2|ایستا|
|15.2|454|افزودن Proxy Configuration مستقل.|proxy|--browser-proxy|proxyPattern|launchArgs|Node|فرمان پاس|
|15.3|455|پشتیبانی از HTTP و SOCKS5 در صورت نیاز محصول.|HTTP و SOCKS5|Config.Proxy|طرح و پورت|proxy-server|Node و LaunchSettings|فرمان پاس|
|15.4|456|مدیریت امن اطلاعات احراز هویت Proxy.|ورودی|endpoint|رد userinfo|بدون نگهداری رمز|Node|پاس سمت پنل|
|15.5|457|اعمال Proxy هنگام راه‌اندازی مرورگر.|Config|launchArgs|normalizeConfig|قبل از exec|LaunchSettings|ایستا|
|15.6|458|نمایش Proxy فعال در پنل.|Status|settings.proxy|تطبیق hello|نمایش پیکربندی|A4|ایستا|
|15.7|459|تست دسترسی واقعی مرورگر از مسیر Proxy.|مرورگر|proxy-server|قطع پروکسی و مشاهده ترافیک|تأیید مسیر خروج|A4|نیازمند اجرا|
|15.8|460|جلوگیری از ثبت رمز Proxy در Log.|ورودی نامعتبر|normalizeConfig|خطای ثابت|بدون بازتاب رمز|LaunchSettings|ایستا|
|15.9|461|مستندسازی تفاوت Proxy محلی با Proxy سرور.|شبکه محلی|Config.Proxy|دامنه پروفایل|مستقل از سرور|A2|راهنما|
|15.10|462|تفکیک TLS بومی مرورگر از uTLS سمت سرور.|مرورگر|TLS بومی|تفکیک از uTLS|مسیر مرورگر|A2|راهنما|
