# مشخصات اتصال OpenCode به ChatGPT از طریق Browser Agent و مبدل ابزار محلی

## ۱. وضعیت، هدف و مبنای بررسی

- وضعیت این سند: **پیشنهاد پیاده‌سازی**؛ افزودن سند به معنای پیاده‌سازی یا تأیید زندهٔ قابلیت‌ها نیست.
- مخزن: `Adiuse/sub2api-`؛ شاخهٔ پایه: `feat/v7-web-api-compatibility`، مرتبط با PR #4.
- نسخهٔ کد بررسی‌شده: `abd35355c8dfa73ffe51f14295c410b943a6d157`.
- هدف: OpenCode فقط به API درگاه Sub2API متصل شود؛ ورود و ارتباط با ChatGPT در پروفایل مرورگر متعلق به همان حساب مدیریت شود.
- اجرای ابزار، مجوز اجرا، Manager، Subagent، فایل‌های پروژه و lifecycle وظیفه متعلق به OpenCode و Bridge پروژه باقی بماند.
- پشتیبانی موردنظر، **تبدیل محلی متن به فراخوانی ابزار در Gateway** است؛ ادعای پشتیبانی بومی ChatGPT Web از function calling نیست.
- موفقیت CI در PR #4، پذیرش زندهٔ این قابلیت جدید با OpenCode را اثبات نمی‌کند.

## ۲. معماری و مرز مسئولیت‌ها

```text
OpenCode Manager / Subagents / Workers
  │ API key محدود به اکوسیستم + درخواست مدل
  ▼
Sub2API Gateway
  ├─ احراز هویت، سیاست حساب و پذیرش قابلیت
  ├─ تبدیل messages/tools/tool results به متن سازگار
  ├─ اعتبارسنجی خروجی و تولید Chat/Responses استاندارد
  └─ اتصال به Browser Agent مربوط به همان حساب
        │ WSS و عملیات مجاز متن
        ▼
Browser Agent + پروفایل اختصاصی مرورگر
        │ ورود کاربر و ارتباط با ChatGPT در مرورگر
        ▼
ChatGPT
```

مدل انتخاب ابزار را پیشنهاد می‌دهد؛ Gateway شکل و اعتبار قرارداد را بررسی می‌کند؛ OpenCode دربارهٔ مجوز و اجرای واقعی تصمیم می‌گیرد. Gateway و Browser Agent نباید Shell، MCP یا ابزار خواندن/نوشتن فایل پروژه را اجرا کنند. فایل نمونه در تست توسط ابزار OpenCode خوانده می‌شود و محتوای لازم به‌صورت نتیجهٔ ابزار به درگاه برمی‌گردد.

Dot مستقیماً با Sessionهای OpenCode همان حساب ارتباط دارد؛ این سند API اتصال Dot را تغییر نمی‌دهد. `job_id`، پذیرش شواهد و Worker Registry متعلق به Bridge پروژه‌اند؛ Gateway می‌تواند شناسهٔ همبستگی آن‌ها را دریافت کند، اما نباید از یک شناسهٔ دلخواه کلاینت، مجوز دسترسی بسازد.

OpenCode همچنان HTTP client درگاه است. «خروج مسئولیت ارتباط با ChatGPT از OpenCode» یعنی نبود credential، ورود و منطق انتقال مستقیم ChatGPT در مسیر انتخاب‌شدهٔ OpenCode، نه حذف درخواست مدل از OpenCode.

## ۳. یافته‌های واقعی در کد پایه

| فایل/بخش | وضعیت مشاهده‌شده | کار لازم |
|---|---|---|
| `backend/internal/service/chatgpt_web_local_compat.go` | `webLocalCompatibility` و `webLocalResult`، آماده‌سازی متن، parse خروجی و اعتبارسنجی JSON/schema موجودند؛ ابزار اجرا نمی‌شود | استفادهٔ مشترک و بررسی سازگاری ورودی OpenCode، نه ساخت مبدل دوم |
| `backend/internal/service/chatgpt_web_transport.go` | مسیر Chat از `parseWebLocalChat`، `prepare`، `parse` و `writeWebLocalChat` استفاده می‌کند | رساندن درخواست Browser-bound مجاز به همین چرخه و آزمون مسیر واقعی |
| `backend/internal/service/chatgpt_web_responses.go` | تبدیل Responses و خروجی ساختاریافتهٔ بافرشده وجود دارد | تکمیل و آزمون function_call/function_call_output در مسیر Browser Agent |
| `backend/internal/service/browser_agent_content.go` | `checkAgentContent` پیش از تبدیل، tools، tool_calls، tool_choice، tool_call_id، role=tool و function_call را رد می‌کند | تفکیک پذیرش API عمومی از پذیرش payload واقعی مرورگر |
| `backend/internal/service/chatgpt_browser_agent.go` | سرویس اتصال Browser Agent موجود است | حفظ binding، لغو، ownership و جلوگیری از fallback در مسیر جدید |
| `backend/internal/pkg/chatgptweb/browser_agent_bridge.go` | پل ارتباط Browser Agent موجود است | تست متن تبدیل‌شده در عبور از پل و کنترل قطع جریان |
| `backend/internal/service/browser_agent_cluster.go` | کد cluster در پایه وجود دارد | آزمون حفظ scope در relay؛ نباید صرفاً از خلاصهٔ قدیمی PR، نبود cluster نتیجه گرفته شود |
| `backend/internal/handler/local_openai_responses.go` | مسیر ذخیره/بازپخش محلی Responses موجود است | بررسی سازگاری مالکیت و replay ابزار با قرارداد جدید |

منابع تکمیلی: [V7_LOCAL_OPENAI_API.md](V7_LOCAL_OPENAI_API.md) و [PR4_CHATGPT_BROWSER_AGENT_CONTINUATION.md](PR4_CHATGPT_BROWSER_AGENT_CONTINUATION.md).

این جدول یک ممیزی کامل کد نیست. در شروع پیاده‌سازی باید call graph واقعی، محل انتخاب حساب و مسیر خطاهای Chat و Responses ثبت و با تست پوشش داده شود.

## ۴. تغییر اصلی: دو مرحلهٔ مستقل اعتبارسنجی

### ۴.۱ پذیرش در API عمومی Gateway

۱. درخواست JSON با کلیدهای تکراری، عمق یا حجم بیش از حد پیش از تبدیل رد شود.
۲. احراز هویت کلید، scope حساب و قابلیت مسیر انتخاب‌شده مشخص شود.
۳. در حالت فعال بودن قابلیت جدید، ابزارهای function، نتایج متنی و انتخاب ابزار معتبر پذیرفته شوند.
۴. ورودی به representation مشترک و typed تبدیل شود؛ تعریف تابع، پیام کاربر و نتیجهٔ ابزار با نقش و مرز مشخص نگهداری شوند.
۵. metadata ابزار و تاریخچه به دستورالعمل و متن قرارداد محلی تبدیل شوند.
۶. خروجی تبدیل، دوباره با validator عملیات واقعی Browser Agent بررسی شود.

حذف عمومی ممنوعیت `tools` از تمام validatorها کافی نیست. اعتبارسنجی API باید از محل فیلد در schema اطلاع داشته باشد؛ مثلاً property کاربر با نام `tools` در JSON Schema با فیلد tools در سطح درخواست یک معنا ندارد. اعتبارسنجی recursive فعلی نباید مبنای پذیرش ابزارهای API شود.

### ۴.۲ قرارداد پایین‌دستی Browser Agent

Browser Agent همچنان فقط عملیات از پیش مجاز را دریافت می‌کند. ابزار function عمومی به دستور اجرای مرورگر، plugin یا hosted tool تبدیل نمی‌شود. ابزارها به‌صورت متن قرارداد به مدل معرفی می‌شوند و نتیجهٔ مدل نیز متن است.

اگر payload تبدیل‌شده در قرارداد متنی فعلی جا می‌گیرد، صرف افزودن این قابلیت در Gateway نیازمند اعلام نسخهٔ جدید WSS نیست. اگر فیلد پروتکل جدیدی واقعاً لازم شد، version negotiation، رد نسخهٔ ناسازگار و migration باید جداگانه مشخص شوند. قابلیت attachments نسخهٔ V2 مستقل از ابزار محلی باقی بماند.

## ۵. قرارداد قابلیت‌ها و rollout

یک flag جدید با نام نهاییِ مورد توافق پیاده‌سازی اضافه شود؛ نام احتمالی `browser_agent_local_tools_enabled` در این سند فقط پیشنهاد است، نه گزینهٔ موجود. مقدار پیش‌فرض خاموش باشد و امکان فعال‌سازی محدود برای یک حساب/گروه فراهم شود.

| قابلیت | دامنهٔ نسخهٔ اول |
|---|---|
| پیام‌های system/developer/user/assistant | تبدیل تعریف‌شده، حفظ ترتیب و نقش؛ عدم ادعای تضمین اولویت بومی در upstream متنی |
| client function tools | نام، توضیح و JSON Schema محدود و معتبر |
| tool choice | none، auto، required و named؛ نام ناموجود قبل از dispatch رد شود |
| parallel_tool_calls | false حداکثر یک فراخوانی؛ true چند فراخوانی معتبر با شناسه‌های مستقل |
| tool results | نتیجهٔ متنی و خطای ابزار به‌شکل دادهٔ متنی؛ پشتیبانی چندمرحله‌ای |
| streaming و unary | هر دو برای Chat Completions و Responses |
| hosted tools / remote MCP / computer use | رد صریح در این مسیر؛ اجرای ابزار MCP در خود OpenCode می‌تواند function محلی باشد |
| arbitrary custom tool formats | خارج از نسخهٔ اول؛ OpenCode باید برای این provider از function استفاده کند |
| تصویر/فایل در tool output | خارج از نسخهٔ اول؛ رد صریح، بدون حذف خاموش محتوا |
| structured output | حفظ قابلیت موجود فقط برای ترکیب‌هایی که تست شده‌اند؛ تعارض با ابزار باید قرارداد مشخص داشته باشد |

لیست مدل‌ها باید از catalog واقعی حساب Browser Agent بیاید؛ مدل یا قابلیت خیالی منتشر نشود. `/v1/models` به‌تنهایی همهٔ قابلیت‌ها را بیان نمی‌کند؛ ماتریس قابلیت اپراتوری و provider config آزموده‌شده نیز منتشر شوند.

## ۶. قرارداد Chat Completions

این مثال‌ها قرارداد هدف‌اند، نه شواهد اجرای موفق؛ `MODEL_FROM_CATALOG` باید با مدل واقعی جایگزین شود.

```json
{
  "model": "MODEL_FROM_CATALOG",
  "messages": [{"role": "user", "content": "فایل نمونه را بخوان و خلاصه کن"}],
  "tools": [{
    "type": "function",
    "function": {
      "name": "read_file",
      "description": "Read an allowed project text file",
      "parameters": {
        "type": "object",
        "properties": {"path": {"type": "string"}},
        "required": ["path"],
        "additionalProperties": false
      }
    }
  }],
  "tool_choice": "auto",
  "parallel_tool_calls": false,
  "stream": false
}
```

فیلدهای اصلی پاسخ فراخوانی ابزار:

```json
{
  "id": "chatcmpl_example",
  "object": "chat.completion",
  "created": 1797292800,
  "model": "MODEL_FROM_CATALOG",
  "choices": [{
    "index": 0,
    "message": {
      "role": "assistant",
      "content": null,
      "tool_calls": [{
        "id": "call_example_1",
        "type": "function",
        "function": {"name": "read_file", "arguments": "{\"path\":\"sample.txt\"}"}
      }]
    },
    "finish_reason": "tool_calls"
  }],
  "usage": null
}
```

OpenCode پیام assistant بالا و پیام زیر را به تاریخچهٔ قبلی اضافه می‌کند و درخواست بعدی را همراه ابزارهای موردنیاز می‌فرستد:

```json
{"role":"tool","tool_call_id":"call_example_1","content":"متن واقعی فایل نمونه"}
```

Gateway تطبیق call ID و نقش را بررسی می‌کند و مدل می‌تواند پاسخ نهایی یا فراخوانی بعدی بدهد. نام `read_file` در مثال قرارداد عمومی است؛ آزمون OpenCode باید از نام و schema واقعی ابزار آن استفاده کند.

## ۷. قرارداد Responses

ابزار در Responses شکل flat دارد؛ تبدیل آن با Chat اشتباه گرفته نشود:

```json
{
  "model": "MODEL_FROM_CATALOG",
  "input": [{"role":"user","content":"فایل نمونه را بخوان"}],
  "tools": [{
    "type":"function",
    "name":"read_file",
    "description":"Read an allowed project text file",
    "parameters":{
      "type":"object",
      "properties":{"path":{"type":"string"}},
      "required":["path"],
      "additionalProperties":false
    }
  }],
  "store": false
}
```

آیتم خروجی هدف:

```json
{"type":"function_call","id":"fc_example","call_id":"call_example_1","name":"read_file","arguments":"{\"path\":\"sample.txt\"}","status":"completed"}
```

در حالت stateless، کلاینت تاریخچهٔ قبلی، آیتم function_call و نتیجهٔ زیر را در درخواست بعدی بازمی‌فرستد:

```json
{"type":"function_call_output","call_id":"call_example_1","output":"متن واقعی فایل"}
```

در حالت ذخیره‌شده، ادامه از `previous_response_id` یا conversation محلی فقط مطابق پشتیبانی واقعی handler انجام شود. برای هر دو، مالکیت، حذف/انقضا، بازپخش و تعارض به‌روزرسانی تست شوند. استفادهٔ هم‌زمان از history و reference نباید پیام‌ها را دوباره اضافه کند؛ ترکیب مبهم رد شود.

نسخهٔ اول باید stateless را پشتیبانی کند تا کارکرد OpenCode به ذخیرهٔ اجباری Gateway وابسته نباشد. شناسه‌های محلی response، item و call از شناسهٔ upstream متمایز و در replay ثابت باشند.

## ۸. آماده‌سازی متن و اعتبارسنجی خروجی

- از `webLocalCompatibility` مشترک استفاده شود؛ قالب envelope، prompt و parser در یک محل نگهداری و نسخه‌بندی شوند.
- schemas و توضیحات ابزار، متن کاربر و tool output در مرزهای صریح encode شوند؛ رشتهٔ دلخواه نباید با concatenation، ساختار قرارداد را ببندد.
- parser فقط envelope موردانتظار را بپذیرد؛ متن شبیه JSON یا code fence در پاسخ عادی، خودکار دستور اجرا نیست.
- نام ابزار عضو allowlist همان درخواست و آرگومان JSON معتبر مطابق schema باشد.
- tool_choice=none هیچ call تولید نکند؛ required یا named در صورت تخلف مدل با خطای روشن پایان یابد.
- نام تکراری ابزار، call ID تکراری در یک نوبت، نتیجهٔ بدون call، نتیجهٔ دوباره در همان تاریخچه و schema پشتیبانی‌نشده رد شوند.
- ساختار JSON دارای duplicate key، دادهٔ اضافی پس از JSON، عمق زیاد یا عدد خارج از محدوده رد شود.
- `$ref` خارجی باعث واکشی URL نشود؛ زیرمجموعهٔ schema پشتیبانی‌شده صریح مستند شود.
- محدودیت‌های موجود، از جمله خروجی محلی ۲ MiB و schema برابر ۶۴ KiB، نقطهٔ شروع‌اند؛ شمار ابزار، طول توضیح، طول نتیجه و بودجهٔ متن تبدیل‌شده نیز محدود و تست شوند.
- هیچ truncation خاموشی برای schema، arguments یا tool results انجام نشود؛ خطای اندازه/context روشن برگردد.
- خروجی مدل حتی پس از اعتبارسنجی schema فقط درخواست اجراست؛ مجوز و sandbox ابزار در OpenCode تعیین‌کننده‌اند.

## ۹. streaming، بافر و پایان پاسخ

خروجی ساختاریافتهٔ ابزار باید ابتدا کامل و محدود بافر، سپس parse و اعتبارسنجی شود. پس از تأیید، Gateway می‌تواند آن را به شکل رویدادهای استاندارد streaming به کلاینت تحویل دهد. این رفتار بافرشده، streaming لحظه‌ای آرگومان از upstream نیست و باید در راهنما ذکر شود.

- Chat: chunk آغاز نقش، deltaهای tool_calls با index و ID پایدار، arguments کامل یا قطعات پس از اعتبارسنجی، finish_reason=tool_calls و سپس `[DONE]`.
- Responses: رویدادهای lifecycle پاسخ، output item مربوط به function_call، arguments delta/done، پایان item و response.completed با ترتیب و sequence سازگار با SDK.
- fixtureهای دقیق wire format باید از قرارداد رسمی و نسخهٔ client واقعی OpenCode ساخته شوند؛ فهرست بالا جای schema مرجع را نمی‌گیرد.
- در شکست قبل از header پاسخ، خطای HTTP استاندارد؛ بعد از آغاز SSE، رویداد خطای سازگار با همان API و بستن جریان.
- خروجی نامعتبر، قطع upstream یا عبور از محدودیت نباید completed موفق یا ابزار نیمه‌کاره تولید کند.
- پاسخ عادی متنی و پاسخ حاوی چند call نیز جداگانه تست شوند.
- usage اندازه‌گیری‌نشده با عدد قطعی معرفی نشود؛ رفتار `usage:null`، برآورد مجزا و `X-Sub2API-Usage-Estimated` حفظ و تست شود.
- در مسیر محلی، نشانگر `X-Sub2API-Web-Compatibility: local` حفظ شود.
- قطع کلاینت به cancellation در WSS و آزادشدن waiter، بافر و slot منتهی شود؛ late frame به درخواست جدید تحویل نشود.

## ۱۰. تاریخچه، هم‌زمانی و محدودیت ادعای مالکیت

هر Session OpenCode باید context منطقی مستقل داشته باشد؛ استفادهٔ مشترک از حساب یا Browser Agent مجوز اشتراک history نیست. اگر مکالمهٔ upstream پایدار استفاده می‌شود، نگاشت آن به scope معتبر و session محلی باید جدا و غیرقابل جعل باشد. اگر درخواست‌ها stateless هستند، این رفتار صریح و تست شود.

برای چند call در یک نوبت، نتیجه‌ها با call ID تطبیق داده شوند، نه موقعیت آرایه. پاسخ خارج از ترتیب مجاز است، ولی call ناشناس یا duplicate در همان history رد شود. نتیجهٔ ابزار خطادار نیز داده است؛ Gateway نباید آن ابزار را اجرا یا دوباره اجرا کند.

در API stateless، صرف دریافت history و یک call ID اثبات نمی‌کند که Gateway آن call را قبلاً صادر کرده است. قرارداد نسخهٔ اول در این حالت فقط **سازگاری داخلی تاریخچه و scope کلید** را تضمین می‌کند. اگر منشأ صادرشدن call الزام باشد، باید ledger محدود به مالک/مکالمه یا receipt امضاشده با پشتیبانی client اضافه شود؛ بدون آن چنین تضمینی ادعا نشود.

Replay یک تاریخچهٔ کامل در API stateless طبیعی است؛ نباید با replay مخرب نتیجهٔ ابزار اشتباه گرفته و به‌صورت سراسری ممنوع شود. در حالت ذخیره‌شده، optimistic concurrency و append اتمیک از افزودن دوبارهٔ یک نتیجه جلوگیری کند.

## ۱۱. جداسازی حساب و مسیریابی

هر اکوسیستم به یک حساب ChatGPT مقید است. کلید API اختصاصی، گروه تک‌حسابی یا سیاست صریح pinning می‌تواند ابزار پیاده‌سازی باشد؛ انتخاب نهایی بعد از بررسی scheduler ثبت شود.

- مجوز حساب از credential معتبر استخراج شود، نه `account_id` دلخواه در body/header.
- model discovery، dispatch، retry، stored response و conversation retrieval همگی همان scope را رعایت کنند.
- گروه تک‌حسابی بدون بررسی fallback group، composite routing، تغییر عضویت و retry کافی نیست.
- snapshot حساب و binding هنگام پذیرش request ثبت شود؛ قطع، revoke یا تعویض identity باید request مربوط را متوقف کند.
- درخواست Browser-bound نباید به OAuth یا حساب دوم fallback کند، حتی اگر آن مسیر سالم باشد.
- کلید حساب اول نباید object ذخیره‌شدهٔ حساب دوم را بخواند یا ادامه دهد؛ خطای دسترسی نباید محتوا را افشا کند.
- project_id و session_id برای trace مفیدند، ولی اعمال جداسازی پروژه نیازمند نگاشت معتبر در Bridge یا credential محدود به پروژه است؛ ID ورودی به‌تنهایی احراز هویت نیست.
- چند پروژهٔ یک حساب می‌توانند از سهمیهٔ همان حساب استفاده کنند؛ سقف هم‌زمانی و fairness نباید history را مخلوط کند.

## ۱۲. خطا، retry و عملیات

| حالت | رفتار هدف پیش از شروع جریان |
|---|---|
| JSON/schema/tool_choice/history نامعتبر | 400 با error سازگار با API و پیام غیرحساس |
| credential نامعتبر یا scope غیرمجاز | 401/403 مطابق middleware موجود |
| مدل یا قابلیت پشتیبانی‌نشده | خطای صریح سازگار با قرارداد موجود، بدون fallback |
| context یا body بیش از حد | 400/413 متناسب با نوع محدودیت |
| rate/concurrency limit | 429 و Retry-After در صورت وجود مقدار معتبر |
| Browser Agent آفلاین یا binding نامعتبر | خطای availability روشن، بدون تغییر حساب |
| خروجی ساختاریافتهٔ نامعتبر مدل | خطای upstream/compatibility، بدون tool call موفق |
| timeout | deadline محدود و آزادسازی منابع |

نام codeهای نهایی با taxonomy موجود تطبیق داده و در tests تثبیت شوند. قطع احراز هویت مرورگر به وضعیت قابل‌مشاهدهٔ نیاز به ورود مجدد منتهی شود؛ OpenCode credential ChatGPT دریافت نکند.

پس از dispatch upstream، retry خودکار در نسخهٔ اول انجام نشود مگر عدم ارسال قطعی اثبات شده باشد. retry ممکن است تولید و هزینه را تکرار کند؛ Gateway نمی‌تواند exactly-once اجرای ابزار در OpenCode را تضمین کند. پس از انتشار call به کلاینت، همان درخواست خودکار بازتولید نشود.

لاگ عملیاتی شامل request ID، حساب داخلی، binding/session نسل اتصال، وضعیت تبدیل، تعداد call، مدت بافر و cancellation باشد. token، cookie، متن کامل فایل و arguments حساس به‌طور پیش‌فرض log نشوند. prompt audit موجود نیز باید سیاست scope، نگهداری و دسترسی مشخص داشته باشد.

feature flag و محدودیت‌ها در config، نمونهٔ deploy و UI وضعیت مستند شوند. خاموش کردن feature درخواست جدید دارای ابزار را رد کند و رفتار درخواست‌های در حال اجرا مشخص باشد؛ replay ذخیره‌شده به‌طور خاموش خراب نشود.

## ۱۳. تجربهٔ اتصال OpenCode

۱. کاربر در مرورگر اختصاصی حساب وارد ChatGPT می‌شود و pairing و تأیید هویت در Sub2API انجام می‌شود.
۲. کلید محدود به همان اکوسیستم برای OpenCode صادر می‌شود.
۳. provider در OpenCode به base URL درگاه و مدل catalog متصل می‌شود؛ کلید در محیط یا secret store نگهداری می‌شود.
۴. ChatGPT OAuth/cookie در تنظیمات این provider در OpenCode لازم نیست.
۵. برای نسخهٔ مشخص OpenCode، یک config معتبر از مستندات همان نسخه تولید و تست شود؛ V1/V2 و نام فیلدهای config حدس زده نشوند.
۶. اگر انتخاب مسیر Browser Agent نیازمند header اختصاصی است، راهنمای provider آن را صریح کند؛ رفتار binding در server همچنان authoritative باشد.
۷. ابزارهای محلی OpenCode و MCP با schema واقعی‌شان تست شوند؛ صرف اعلام یک مدل به‌عنوان tool-capable کافی نیست.

## ۱۴. ماتریس آزمون اجباری

| سطح | سناریو | معیار پذیرش |
|---|---|---|
| unit admission | ابزار فعال/خاموش، role=tool، function_call_output | پذیرش فقط در feature فعال و قرارداد مجاز |
| unit schema | نام ناشناس، required، named، schema نامعتبر، duplicate key، `$ref` خارجی | رد بدون dispatch یا fetch خارجی |
| unit parser | متن عادی شبیه ابزار، JSON ناقص، آرگومان اضافی، خروجی بزرگ | هیچ call قابل‌اجرای نامعتبر صادر نشود |
| unit history | orphan، duplicate، نتیجهٔ خارج ترتیب، replay stateless | تطبیق درست و عدم منع replay معتبر |
| integration Chat | unary و SSE، چندمرحله‌ای و parallel | پیام و finish reason مطابق قرارداد |
| integration Responses | stateless، store، previous response و conversation | IDs پایدار، append اتمیک و ownership |
| transport | قطع WSS، late frame، reconnect، lease/revoke | عدم تحویل اشتباه، آزادشدن منابع، عدم fallback |
| cluster | relay به owner و تغییر ownership حین درخواست | حفظ binding و scope، شکست روشن در ابهام |
| isolation | حساب اول قطع، حساب دوم سالم | هیچ dispatch به حساب دوم یا OAuth |
| concurrency | دو Session هم‌زمان روی یک حساب | هیچ اختلاط پیام، tool result یا شناسه |
| compatibility | tools خاموش و payloadهای text/V2 قبلی | عدم regression و حفظ validator پایین‌دستی |
| resource | بافر بزرگ، slow client، timeout، cancellation | سقف حافظه و deadline قابل‌اندازه‌گیری |
| live OpenCode | خواندن sample.txt با ابزار واقعی | یک چرخهٔ کامل روی حساب تعیین‌شده |
| live permissions | رد مجوز ابزار توسط کاربر | Gateway ابزار را اجرا نکند؛ پاسخ خطا قابل ادامه باشد |
| live subagents | Manager و دو Subagent در همان Server | context مستقل و مصرف همان حساب |

fixtureهای mock برای صحت پروتکل لازم‌اند، اما جای آزمون واقعی ChatGPT Web و OpenCode را نمی‌گیرند.

## ۱۵. مراحل پیاده‌سازی و تعریف پایان

### مرحله A — ثبت قرارداد و baseline

- نسخهٔ OpenCode، SDK/provider، مدل و commit Gateway ثبت شوند.
- درخواست واقعی OpenCode با دادهٔ غیرحساس capture و schema ابزارها بررسی شود.
- مسیر dispatch، admission و writerهای مشترک روی commit پایه مشخص شوند.
- قرارداد قابلیت‌ها، خطاها و محدودیت‌های schema نهایی شود.

### مرحله B — مسیر Gateway-local tools

- admission typed و feature flag پیاده شود.
- prepare/parse/writer مشترک به مسیر Browser Agent متصل شود.
- validator پایین‌دستی همچنان عملیات غیرمجاز را رد کند.
- unit و integrationهای Chat/Responses و streaming اضافه شوند.

### مرحله C — scope، lifecycle و پایداری

- pinning حساب، cancellation، عدم fallback، replay و ownership تست/تکمیل شوند.
- محدودیت حافظه، deadline، لاگ و شاخص‌های پایش پیاده شوند.
- migration فقط در صورت نیاز واقعی به دادهٔ جدید اضافه شود؛ ابزار محلی به‌تنهایی الزام ساخت ledger ندارد.

### مرحله D — پذیرش واقعی و انتشار

- یک فایل نمونه با محتوای معلوم در workspace آزمایشی ساخته شود.
- OpenCode از طریق Gateway call واقعی صادر کند، ابزار محلی اجرا و نتیجه با همان ID بازگردد.
- پاسخ نهایی بر اساس محتوای واقعی فایل باشد؛ trace حساب و request بدون secrets ثبت شود.
- آزمون رد مجوز، دو Subagent، لغو و قطع حساب اول در حضور حساب دوم انجام شود.
- CI متناسب با فایل‌های تغییرکرده و regression suiteهای Browser Agent/compatibility پاس شوند.
- راهنمای اپراتور، config آزموده‌شدهٔ OpenCode و ماتریس قابلیت‌ها به‌روز شوند.
- feature فقط بعد از شواهد فوق برای حساب‌های موردنظر فعال شود.

خروجی پذیرش باید commit، نسخهٔ OpenCode، transport، مدل، سناریوها، نتیجه و محدودیت‌های باقی‌مانده را ثبت کند. تا آن زمان عبارت «سازگار با OpenCode» فقط برای مسیرها و قابلیت‌های واقعاً آزموده‌شده مجاز است.
