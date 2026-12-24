# بررسی سازگاری ریپوهای Dot Connector با احراز هویت Sub2API+

> آخرین مرجع ممیزی دوسویه ۱۶ الزام: [گزارش نهایی و ماتریس ۵۸ ردیفی](DOT_CONNECTOR_REQUIREMENT_AUDIT_FINAL_FA.md) و [CSV](DOT_CONNECTOR_REQUIREMENT_TRACE.csv). بخش‌های محلی recovery، read admission، approval journal و file/task evidence تکمیل شده‌اند؛ مسیرهای upstream واقعی همچنان غیرفعال هستند.

> آخرین وضعیت توسعه و پذیرش: [بازممیزی و ماتریس PR7](DOT_CONNECTOR_ACCEPTANCE_REAUDIT_FA.md). فقط Browser Agent موجود؛ OAuth/Hermes، MCP سفارشی، احراز هویت موازی و fallback وارد نشده‌اند. تکمیل زندهٔ ۱۶ معیار احراز نشده است.

کد و مستندات هر شش ریپو را در GitHub بررسی کردم. از نظر سازگاری با روش احراز هویت Browser Agent که در PR #4 و PR #6 توسعه دادیم، **Agent Tincan نزدیک‌ترین گزینه به معماری ماست.**

## ۱. مقایسه روش‌های احراز هویت

| ریپو | روش احراز هویت | سازگاری با Browser Agent ما |
| --- | --- | --- |
| **Agent Tincan** | نشست واقعی مرورگر Chrome | بسیار بالا |
| **Beeper/chatgpt-dots** | Access Token و Session Token مرورگر | بالا، نیازمند تطبیق |
| OpenAI Dot Adapter | OAuth حساب Codex یا Hermes | سازگار با مسیر OAuth قدیمی ما |
| Dots Bridge | Custom MCP + OAuth | پایین |
| AgentPeers | MCP Events | پایین |
| Dotline | توکن سرویس پیام‌رسان واسط | پایین |

## ۲. Agent Tincan؛ بهترین گزینه برای ما

[**mvanhorn/agent-tincan**](https://github.com/mvanhorn/agent-tincan?utm_source=chatgpt.com)

زبان Go و JavaScript

بیشترین همخوانی معماری

نکته بسیار مهمی در [مستندات افزونه مرورگر این ریپو](https://github.com/mvanhorn/agent-tincan/blob/main/extension/README.md?utm_source=chatgpt.com) پیدا کردم.

این پروژه برای ارتباط با Dot از **همان نشست احراز هویت‌شده ChatGPT معمولی** استفاده می‌کند و برای Dot احراز هویت جداگانه ندارد.

| مشخصه | Sub2API+ ما | Agent Tincan |
| --- | --- | --- |
| ورود واقعی کاربر در مرورگر | دارد | دارد |
| استفاده از نشست ChatGPT | دارد | دارد |
| نگهداری اطلاعات احراز هویت در مرورگر | دارد | دارد |
| عملیات محدود و از پیش تعریف‌شده | دارد | دارد |
| ارتباط با ChatGPT معمولی | دارد | دارد |
| ارتباط اختصاصی با Dot | ندارد | دارد |
| نیاز به Custom MCP | ندارد | ندارد |

عملیات اختصاصی Dot که در این ریپو پیاده‌سازی شده‌اند:

- `dots.primary` — شناسایی Dot اصلی حساب
- `dots.detail` — دریافت اطلاعات و پیام‌های Dot
- `dots.send` — ارسال پیام به Dot
- `dots.close` — بستن تب اختصاصی ارتباط

این دقیقاً همان نوع توسعه‌ای است که Browser Agent ما به آن نیاز دارد.

## ۳. Beeper؛ بهترین مکمل Agent Tincan

[**beeper/chatgpt-dots**](https://github.com/beeper/chatgpt-dots?utm_source=chatgpt.com)

زبان Go

مناسب برای توسعه قابلیت‌های تکمیلی Dot

فایل‌های زیر را بررسی کردم:

- [pkg/connector/login.go](https://github.com/beeper/chatgpt-dots/blob/main/pkg/connector/login.go?utm_source=chatgpt.com)
- [pkg/chatgpt/client.go](https://github.com/beeper/chatgpt-dots/blob/main/pkg/chatgpt/client.go?utm_source=chatgpt.com)

این پروژه نیز از نشست حساب ChatGPT استفاده می‌کند، اما برخلاف معماری ما، اطلاعات احراز هویت را برای استفاده در HTTP Client خودش دریافت و نگهداری می‌کند.

بنابراین بهتر است سیستم احراز هویت Beeper را وارد پروژه نکنیم و صرفاً قابلیت‌های ارتباطی آن را با Browser Agent موجود تطبیق دهیم.

نوع مجوز مانع مطالعه یا انتخاب فنی نیست؛ تعهدات بازنشر در زمان توزیع مستقل مدیریت می‌شوند. در این دور، علت عدم انتقال transport Beeper، وابستگی فنی به auth و قرارداد تأییدنشدهٔ upstream است.

## ۴. گزینهٔ تاریخی OAuth (رد شده در تصمیم نهایی مالک)

[**chryzxc/openai-dot-adapter**](https://github.com/chryzxc/openai-dot-adapter?utm_source=chatgpt.com)

زبان Python

این ریپو از روش متفاوتی استفاده می‌کند. طبق [مستندات خودش](https://github.com/chryzxc/openai-dot-adapter/blob/main/README.md?utm_source=chatgpt.com)، ورود از طریق Codex OAuth یا Hermes الزامی است و نشست مرورگر به‌تنهایی کافی نیست.

از آنجا که Sub2API+ ما از قبل OAuth حساب Codex را نیز پشتیبانی می‌کند، این پروژه ارزش بررسی جداگانه دارد.

در نتیجه، از نظر معماری امکان بررسی **دو مسیر مستقل ارتباط با Dot** را داریم:

```mermaid
flowchart TD
    A[OpenCode] <--> B[Sub2API+]
    B <--> C[Dot Connector - ماژول جدید مشترک]
    C <--> D[Browser Agent - احراز هویت موجود]
    C <--> E[Codex OAuth - احراز هویت موجود]
    D <--> F[Agent Tincan / Beeper]
    E <--> G[OpenAI Dot Adapter]
    F <--> H[Dot واقعی حساب ChatGPT Plus]
    G <--> H
```

## ۵. اولویت انتخاب ریپوها (مقایسهٔ تاریخی)

| اولویت | ریپو | بخش مورد استفاده |
| --- | --- | --- |
| ۱ | Agent Tincan | اتصال Dot به Browser Agent |
| ۲ | Beeper | پیام‌رسانی، رویدادها، فایل‌ها و بازیابی ارتباط |
| ۳ | OpenAI Dot Adapter | بررسی اتصال Dot از مسیر Codex OAuth |
| ۴ | Dots Bridge | قرارداد سازگار با OpenCode |
| ۵ | AgentPeers | مدیریت ارتباط و وظایف Agentها |
| ۶ | Dotline | الگوی صف و تحویل پیام |

**تصمیم نهایی مالک: فقط Agent Tincan و Beeper به‌عنوان منابع منطقی/فنی، و فقط Browser Agent فعلی به‌عنوان transport احراز هویت. مسیرهای OAuth/Hermes/Custom MCP رد شده‌اند.**

به این ترتیب نه نیازی به بازسازی سیستم احراز هویت داریم، نه الزاماً به Custom MCP یا اشتراک Business.

البته سازگاری معماری این ریپوها را از روی کد و مستندات احراز کرده‌ام؛ سازگاری عملی پروتکل‌های غیررسمی آن‌ها با حساب Plus و Browser Agent خودمان همچنان نیازمند آزمون زنده است. هیچ تغییری نیز در ریپوی اصلی ایجاد نکرده‌ام.

## به‌روزرسانی توسعه

نتیجه‌ی فعلی در [DOT_CONNECTOR_IMPLEMENTATION_FA.md](DOT_CONNECTOR_IMPLEMENTATION_FA.md) ثبت شده است. وجود پیاده‌سازی غیررسمی در یک پروژه مجوز یا اثبات عملکرد Dot این حساب نیست. Journal داخلی پیاده و آزموده شده، اما مسیر اتصال عملیاتی هنوز بسته نشده است. Codex OAuth/Hermes و GPT fallback اضافه نشده‌اند.
