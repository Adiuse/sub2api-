# ماتریس ممیزی ایستای PR ۴

مبنای بررسی `bec06b2e` است. این گزارش تغییرات همین کامیت را نیز در نظر می‌گیرد. شمارهٔ هر ردیف، خط سند ورودی است. «مسیر موجود» یعنی اتصال ایستای کد شناسایی شد. وجود آزمون، اجرای آن روی این نسخه را اثبات نمی‌کند.

مسیرها در [Agent](../backend/internal/pkg/chatgptbrowseragent)، [Gateway](../backend/internal/service/chatgpt_browser_agent.go)، [Handler](../backend/internal/handler/openai_gateway_browser_agent.go)، [پنل](../frontend/src/components/admin/account/BrowserAgentPairingModal.vue) و [مهاجرت](../backend/migrations/259_browser_agent_state.sql) قرار دارند.

پروتکل اتصال نسخهٔ ۲ مستلزم ارتقای هم‌زمان هر دو طرف است. قرارداد عملیات نسخهٔ ۱ باقی می‌ماند. آزمون‌های Node روی دادهٔ مصنوعی انجام شدند. آزمون‌های Go تغییرات جدید در این ممیزی اجرا نشده‌اند.

[CI مبنا](https://github.com/Adiuse/sub2api-/actions/runs/49387489902) و [اسکن مبنا](https://github.com/Adiuse/sub2api-/actions/runs/49387490078)

## ۱. مدیریت نادرست خطاهای اتصال WSS

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 32 | ایجاد Error Classification مرکزی. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 33 | تعریف کدهای مجزا: | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 34 | `credential_rejected` | ServeConnection | credential_rejected | errors.Is | eraseRemoteCredential | RemoteHandshakeErrorClassification + RemoteRecoveryAndRevocation | جزئی، رد واقعی پس از اتصال جداگانه تست نشده |
| 35 | `retryable` | ServeConnection | retryable | remoteHandshakeError | reconnect | BrowserAgentSecurePairing + RemoteRecoveryAndRevocation | قطعی شبیه‌سازی‌شده |
| 36 | `identity_mismatch` | acceptIdentity | identity_mismatch | storedHash + version | markAccountUnavailable | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | جزئی، تغییر حساب زنده باز است |
| 37 | `interaction_required` | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 38 | `protocol_incompatible` | hello / proof challenge | BindingProtocol | ServeConnection / runRemoteSession | protocol_incompatible | GatewayClassificationDoesNotExposeDetails | اصلاح، ناسازگاری در اتصال قبل از شناسایی حساب ثبت سراسری ندارد |
| 39 | `rate_limited` | UpstreamHTTPError | result.rate_limited | browserAgentResultError | HTTP 429 | BrowserAgentResultErrorPreservesUpstreamStatus | اصلاح، آزمون کد به‌تنهایی محدود |
| 40 | استفاده از طبقه‌بندی مشترک در Handshake و اتصال فعال. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 41 | خطاهای موقت باعث Reconnect شوند. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 42 | ردشدن واقعی Credential باعث توقف و درخواست Pairing مجدد شود. | ServeConnection | credential_rejected | errors.Is | eraseRemoteCredential | RemoteHandshakeErrorClassification + RemoteRecoveryAndRevocation | جزئی، رد واقعی پس از اتصال جداگانه تست نشده |
| 43 | برای خطاهای ناشناخته رفتار امن همراه با Retry محدود و ثبت هشدار تعریف شود. | remoteFrame | errRemoteUnknown | شمارنده و backoff | توقف پس از ۵ ناشناخته، ادامه برای قطعی موقت | RemoteRecoveryAndRevocation | جزئی، زمان‌بندی و پنج خطای متوالی آزمون مستقل ندارند |
| 44 | Backoff تصاعدی و محدودیت تلاش مجدد پیاده‌سازی شود. | remoteFrame | errRemoteUnknown | شمارنده و backoff | توقف پس از ۵ ناشناخته، ادامه برای قطعی موقت | RemoteRecoveryAndRevocation | جزئی، زمان‌بندی و پنج خطای متوالی آزمون مستقل ندارند |
| 45 | خطاهای پروتکل از خطاهای اعتبارنامه تفکیک شوند. | hello / proof challenge | BindingProtocol | ServeConnection / runRemoteSession | protocol_incompatible | GatewayClassificationDoesNotExposeDetails | اصلاح، ناسازگاری در اتصال قبل از شناسایی حساب ثبت سراسری ندارد |
| 49 | قطع موقت دیتابیس. | ServeConnection | retryable | remoteHandshakeError | reconnect | BrowserAgentSecurePairing + RemoteRecoveryAndRevocation | قطعی شبیه‌سازی‌شده |
| 50 | قطع شبکه. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 51 | Restart شدن Gateway. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 52 | ردشدن واقعی Token. | ServeConnection | credential_rejected | errors.Is | eraseRemoteCredential | RemoteHandshakeErrorClassification + RemoteRecoveryAndRevocation | جزئی، رد واقعی پس از اتصال جداگانه تست نشده |
| 53 | دریافت Error Frame با کد ناشناخته. | remoteFrame | errRemoteUnknown | شمارنده و backoff | توقف پس از ۵ ناشناخته، ادامه برای قطعی موقت | RemoteRecoveryAndRevocation | جزئی، زمان‌بندی و پنج خطای متوالی آزمون مستقل ندارند |
| 54 | بازیابی اتصال بدون Pairing مجدد. | BrowserAgentConnect | error_code | remoteHandshakeError | runRemoteReconnectLoop | RemoteRecoveryAndRevocation | مسیر موجود |
| 56 | معیار پایان: خطای موقت هیچ‌وقت نباید باعث از دست رفتن دائمی اتصال Agent شود. | remoteFrame | errRemoteUnknown | شمارنده و backoff | توقف پس از ۵ ناشناخته، ادامه برای قطعی موقت | RemoteRecoveryAndRevocation | جزئی، زمان‌بندی و پنج خطای متوالی آزمون مستقل ندارند |

## ۲. مدیریت اشتباه CAPTCHA و Interaction Required

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 76 | افزودن وضعیت مستقل `interaction_required`. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 77 | انتقال ErrorCode از Agent به Gateway بدون تغییر معنا. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 78 | جلوگیری از اجرای درخواست‌های جدید روی حساب دارای این وضعیت. | suspendIdentity | ready=false | IsAvailable / execute | رد درخواست جدید | BrowserAgentPendingAndChallengeStates | مسیر موجود |
| 79 | نمایش وضعیت چالش در پنل مدیریت. | Status | getBrowserAgentStatus | statusLabel + identity_fingerprint | BrowserAgentPairingModal.vue | admin.accounts.browserAgent.spec.ts | جزئی، آزمون API و بازبینی قالب، بدون آزمون بصری |
| 80 | مشخص‌کردن اینکه کاربر باید در مرورگر چه اقدامی انجام دهد. | Status | getBrowserAgentStatus | statusLabel + identity_fingerprint | BrowserAgentPairingModal.vue | admin.accounts.browserAgent.spec.ts | جزئی، آزمون API و بازبینی قالب، بدون آزمون بصری |
| 81 | جلوگیری از فعال‌سازی خودکار حساب صرفاً با تأیید دو Endpoint هویت. | interaction_required | ConfirmIdentity | ConfirmIdentityBinding + checkCatalog | consumeReady + activateIdentity | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | باز، رفع چالش مختص مکالمه با کاتالوگ اثبات نمی‌شود |
| 82 | پس از تعامل کاربر، بررسی مجدد Session و Profile انجام شود. | interaction_required | ConfirmIdentity | ConfirmIdentityBinding + checkCatalog | consumeReady + activateIdentity | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | باز، رفع چالش مختص مکالمه با کاتالوگ اثبات نمی‌شود |
| 83 | تطبیق هویت جدید با هویت قبلاً تأییدشده اجباری باشد. | acceptIdentity | identity_mismatch | storedHash + version | markAccountUnavailable | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | جزئی، تغییر حساب زنده باز است |
| 84 | فقط پس از تکمیل تمام بررسی‌ها حساب به Ready بازگردد. | issueBinding | ready + nonce + scope | consumeReady | activateIdentity + UPDATE مشروط | ReadyBoundToCurrentChallenge | اصلاح، آزمون جدید اجرا نشده |
| 88 | CAPTCHA. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 89 | Login Required. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 90 | Interaction Required. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 91 | HTTP 403. | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 92 | حل چالش توسط کاربر. | interaction_required | ConfirmIdentity | ConfirmIdentityBinding + checkCatalog | consumeReady + activateIdentity | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | باز، رفع چالش مختص مکالمه با کاتالوگ اثبات نمی‌شود |
| 93 | حل‌نشدن چالش. | interaction_required | ConfirmIdentity | ConfirmIdentityBinding + checkCatalog | consumeReady + activateIdentity | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | باز، رفع چالش مختص مکالمه با کاتالوگ اثبات نمی‌شود |
| 94 | تغییر حساب پس از حل چالش. | acceptIdentity | identity_mismatch | storedHash + version | markAccountUnavailable | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | جزئی، تغییر حساب زنده باز است |
| 96 | معیار پایان: هیچ حسابی بدون عبور از فرایند کامل بازیابی هویت و چالش امنیتی قابل استفاده نشود. | interaction_required | ConfirmIdentity | ConfirmIdentityBinding + checkCatalog | consumeReady + activateIdentity | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | باز، رفع چالش مختص مکالمه با کاتالوگ اثبات نمی‌شود |

## ۳. اصلاح State Machine احراز هویت

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 112 | بازطراحی State Machine. | answerRemoteIdentityChallenge | identity_unavailable / identity | acceptIdentity | identity_pending یا pending_confirmation | BrowserAgentPendingAndChallengeStates + ConfirmationBoundToObservation | جزئی، SQL شبیه‌سازی شده |
| 113 | تفکیک `identity_pending` از `pending_confirmation`. | answerRemoteIdentityChallenge | identity_unavailable / identity | acceptIdentity | identity_pending یا pending_confirmation | BrowserAgentPendingAndChallengeStates + ConfirmationBoundToObservation | جزئی، SQL شبیه‌سازی شده |
| 114 | جلوگیری از نمایش دکمه تأیید قبل از دریافت Identity Fingerprint. | Status | getBrowserAgentStatus | statusLabel + identity_fingerprint | BrowserAgentPairingModal.vue | admin.accounts.browserAgent.spec.ts | جزئی، آزمون API و بازبینی قالب، بدون آزمون بصری |
| 115 | جلوگیری از فعال‌شدن حساب بدون Identity معتبر. | issueBinding | ready + nonce + scope | consumeReady | activateIdentity + UPDATE مشروط | ReadyBoundToCurrentChallenge | اصلاح، آزمون جدید اجرا نشده |
| 116 | جلوگیری از تأیید هویت منقضی‌شده. | observe | confirmation + confirmUntil | stateMu + lease + digest | ConfirmIdentity | ConfirmationBoundToObservation + ReadyBoundToCurrentChallenge | جزئی، اجرای race detector لازم است |
| 117 | جلوگیری از تأیید هویت متعلق به Agent یا Profile دیگر. | issueBinding | ready + nonce + scope | consumeReady | activateIdentity + UPDATE مشروط | ReadyBoundToCurrentChallenge | اصلاح، آزمون جدید اجرا نشده |
| 118 | تعریف انتقال مجاز بین وضعیت‌ها. | ServeConnection | migration 259 | شرط وضعیت و lease | Status + state_changed_at + blocked_reason | BrowserAgentPendingAndChallengeStates | جزئی، ثبت زمان همهٔ گذارها و همگامی لحظه‌ای پنل اثبات نشده |
| 119 | ثبت تاریخ آخرین تغییر وضعیت. | ServeConnection | migration 259 | شرط وضعیت و lease | Status + state_changed_at + blocked_reason | BrowserAgentPendingAndChallengeStates | جزئی، ثبت زمان همهٔ گذارها و همگامی لحظه‌ای پنل اثبات نشده |
| 120 | ثبت علت غیرفعال‌شدن حساب. | ServeConnection | migration 259 | شرط وضعیت و lease | Status + state_changed_at + blocked_reason | BrowserAgentPendingAndChallengeStates | جزئی، ثبت زمان همهٔ گذارها و همگامی لحظه‌ای پنل اثبات نشده |
| 121 | جلوگیری از Race Condition بین تأیید مدیر و تغییر وضعیت Agent. | observe | confirmation + confirmUntil | stateMu + lease + digest | ConfirmIdentity | ConfirmationBoundToObservation + ReadyBoundToCurrentChallenge | جزئی، اجرای race detector لازم است |
| 127 | Unpaired | CreatePairing | pairing_pending | ServeConnection + proof | paired سپس identity_pending | BrowserAgentSecurePairing | جزئی، بدون رکورد معادل Unpaired و paired گذراست |
| 129 | Paired | CreatePairing | pairing_pending | ServeConnection + proof | paired سپس identity_pending | BrowserAgentSecurePairing | جزئی، بدون رکورد معادل Unpaired و paired گذراست |
| 131 | Identity Pending | answerRemoteIdentityChallenge | identity_unavailable / identity | acceptIdentity | identity_pending یا pending_confirmation | BrowserAgentPendingAndChallengeStates + ConfirmationBoundToObservation | جزئی، SQL شبیه‌سازی شده |
| 133 | Pending Confirmation | answerRemoteIdentityChallenge | identity_unavailable / identity | acceptIdentity | identity_pending یا pending_confirmation | BrowserAgentPendingAndChallengeStates + ConfirmationBoundToObservation | جزئی، SQL شبیه‌سازی شده |
| 135 | Active / Ready | issueBinding | ready + nonce + scope | consumeReady | activateIdentity + UPDATE مشروط | ReadyBoundToCurrentChallenge | اصلاح، آزمون جدید اجرا نشده |
| 139 | `reauth_required` | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 140 | `interaction_required` | Execute / readIdentity | identity_required / unavailable | suspendIdentity | status + scheduler block | contract.mjs HTTP 401/403 + BrowserAgentPendingAndChallengeStates | شبیه‌سازی، بدون چالش زنده |
| 141 | `identity_mismatch` | acceptIdentity | identity_mismatch | storedHash + version | markAccountUnavailable | BrowserAgentPendingAndChallengeStates + ReadyBoundToCurrentChallenge | جزئی، تغییر حساب زنده باز است |
| 142 | `agent_offline` | agent.done / disconnect | profile_offline یا قطع WSS | کنترل scope | Status | RemoteRecoveryAndRevocation | اصلاح، پیام خروج پروفایل به تحویل شبکه وابسته است |
| 143 | `profile_offline` | agent.done / disconnect | profile_offline یا قطع WSS | کنترل scope | Status | RemoteRecoveryAndRevocation | اصلاح، پیام خروج پروفایل به تحویل شبکه وابسته است |
| 144 | `revoked` | RevokeBrowserAgent | DELETE + HTTP 204 | revoke() در Vue | پیام disconnected | admin.accounts.browserAgent.spec.ts | جزئی، لغو سرور قطعی است، حذف محلی رسید ندارد |
| 145 | `protocol_incompatible` | hello / proof challenge | BindingProtocol | ServeConnection / runRemoteSession | protocol_incompatible | GatewayClassificationDoesNotExposeDetails | اصلاح، ناسازگاری در اتصال قبل از شناسایی حساب ثبت سراسری ندارد |
| 147 | معیار پایان: وضعیت نمایش‌داده‌شده در پنل، وضعیت واقعی Gateway و وضعیت واقعی Agent کاملاً یکسان باشند. | ServeConnection | migration 259 | شرط وضعیت و lease | Status + state_changed_at + blocked_reason | BrowserAgentPendingAndChallengeStates | جزئی، ثبت زمان همهٔ گذارها و همگامی لحظه‌ای پنل اثبات نشده |

## ۴. اجرای واقعی محدودیت حجم پاسخ

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 161 | استفاده از `maxResponseBytes` در `Agent.Execute`. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 162 | شمارش مجموع بایت‌های پاسخ، نه فقط اندازه هر فریم. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 163 | اعمال سقف مجزا برای هر Operation. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 164 | توقف درخواست در زمان عبور از سقف. | fetch / session.execute | cancel + request_id | request.cancel / abortFetch | حذف pending | GatewayCancelsOversizedStream | جزئی، لغو ناشی از حجم آزموده شده، قطع دستی مرورگر باز است |
| 165 | ارسال Cancellation به Browser Agent. | fetch / session.execute | cancel + request_id | request.cancel / abortFetch | حذف pending | GatewayCancelsOversizedStream | جزئی، لغو ناشی از حجم آزموده شده، قطع دستی مرورگر باز است |
| 166 | آزادسازی منابع و حافظه پس از توقف. | fetch / session.execute | cancel + request_id | request.cancel / abortFetch | حذف pending | GatewayCancelsOversizedStream | جزئی، لغو ناشی از حجم آزموده شده، قطع دستی مرورگر باز است |
| 167 | تعریف خطای مشخص برای Response Too Large. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 168 | اعمال محدودیت تجمیعی در Gateway. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 169 | کنترل Backpressure در Streaming. | CDP readLoop | صف محدود + pending | ۴ درخواست و ۵ دقیقه | لغو یا بستن اتصال کند | GatewayCancelsOversizedStream | جزئی، بار و callback مسدود آزمون نشده‌اند |
| 170 | تعریف محدودیت زمان پاسخ و تعداد درخواست هم‌زمان. | CDP readLoop | صف محدود + pending | ۴ درخواست و ۵ دقیقه | لغو یا بستن اتصال کند | GatewayCancelsOversizedStream | جزئی، بار و callback مسدود آزمون نشده‌اند |
| 171 | جلوگیری از رشد نامحدود Bufferها. | CDP readLoop | صف محدود + pending | ۴ درخواست و ۵ دقیقه | لغو یا بستن اتصال کند | GatewayCancelsOversizedStream | جزئی، بار و callback مسدود آزمون نشده‌اند |
| 175 | پاسخ زیر سقف. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 176 | پاسخ دقیقاً برابر سقف. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 177 | پاسخ بالاتر از سقف. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 178 | پاسخ چندفریمی با حجم تجمیعی بیش از سقف. | operationSpecs | Execute + ResponseLimit | ConsumeResponse | ErrResponseTooLarge | CumulativeOperationLimits + GatewayCancelsOversizedStream + contract.mjs | مسیر موجود، آزمون ۳۲ MiB محلی موفق |
| 179 | قطع درخواست هنگام Streaming. | fetch / session.execute | cancel + request_id | request.cancel / abortFetch | حذف pending | GatewayCancelsOversizedStream | جزئی، لغو ناشی از حجم آزموده شده، قطع دستی مرورگر باز است |
| 181 | معیار پایان: هیچ پاسخ بزرگی نتواند باعث مصرف نامحدود حافظه Agent یا Gateway شود. | CDP readLoop | صف محدود + pending | ۴ درخواست و ۵ دقیقه | لغو یا بستن اتصال کند | GatewayCancelsOversizedStream | جزئی، بار و callback مسدود آزمون نشده‌اند |

## ۵. مستقل‌کردن کلید هش هویت از JWT Secret

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 197 | ایجاد تنظیم مستقل `BROWSER_AGENT_IDENTITY_HASH_KEY`. | BROWSER_AGENT_IDENTITY_HASH_KEY | ProvideBrowserAgentService | browserIdentityConfig | hashIdentityID | BrowserIdentityRestartAndRotation | آزمون بازسازی سرویس، بدون راه‌اندازی واقعی میزبان |
| 198 | تولید کلید تصادفی رمزنگاری‌شده حداقل ۳۲ بایتی. | openssl rand -base64 32 | Secret Manager | browserIdentityConfig | عدم جفت‌سازی بدون کلید | راهنمای docs/chatgpt-browser-agent.md | باز، تأمین و نگهداری راز با استقرار است |
| 199 | ذخیره امن کلید در Secret Management. | openssl rand -base64 32 | Secret Manager | browserIdentityConfig | عدم جفت‌سازی بدون کلید | راهنمای docs/chatgpt-browser-agent.md | باز، تأمین و نگهداری راز با استقرار است |
| 200 | عدم وابستگی کلید به JWT. | BROWSER_AGENT_IDENTITY_HASH_KEY | ProvideBrowserAgentService | browserIdentityConfig | hashIdentityID | BrowserIdentityRestartAndRotation | آزمون بازسازی سرویس، بدون راه‌اندازی واقعی میزبان |
| 201 | تعریف Key Version. | BROWSER_AGENT_IDENTITY_HASH_KEY | ProvideBrowserAgentService | browserIdentityConfig | hashIdentityID | BrowserIdentityRestartAndRotation | آزمون بازسازی سرویس، بدون راه‌اندازی واقعی میزبان |
| 202 | طراحی Key Rotation. | migration 259 | identity_key_version | acceptIdentity | رد هش قدیمی و جفت‌سازی مجدد | BrowserIdentityRestartAndRotation | جزئی، مهاجرت دادهٔ واقعی باز است |
| 203 | تعیین تکلیف هش‌های قدیمی هنگام مهاجرت. | migration 259 | identity_key_version | acceptIdentity | رد هش قدیمی و جفت‌سازی مجدد | BrowserIdentityRestartAndRotation | جزئی، مهاجرت دادهٔ واقعی باز است |
| 204 | جلوگیری از فعال‌شدن اشتباه حساب‌های قدیمی. | migration 259 | identity_key_version | acceptIdentity | رد هش قدیمی و جفت‌سازی مجدد | BrowserIdentityRestartAndRotation | جزئی، مهاجرت دادهٔ واقعی باز است |
| 205 | افزودن تست Restart و تغییر JWT Secret. | BROWSER_AGENT_IDENTITY_HASH_KEY | ProvideBrowserAgentService | browserIdentityConfig | hashIdentityID | BrowserIdentityRestartAndRotation | آزمون بازسازی سرویس، بدون راه‌اندازی واقعی میزبان |
| 207 | معیار پایان: تغییر JWT Secret نباید باعث تغییر هویت شناخته‌شده حساب‌های Browser Agent شود. | BROWSER_AGENT_IDENTITY_HASH_KEY | ProvideBrowserAgentService | browserIdentityConfig | hashIdentityID | BrowserIdentityRestartAndRotation | آزمون بازسازی سرویس، بدون راه‌اندازی واقعی میزبان |

## ۶. اصلاح لغو اتصال و حذف Credential محلی

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 224 | تعریف پیام Revoke در پروتکل WSS. | Revoke | session.revoke | runRemoteSession + scope | cancelSession + requestsWG | RemoteRecoveryAndRevocation | جزئی، درخواست فعال در لحظهٔ لغو تست مستقل ندارد |
| 225 | ارسال اطلاعیه لغو به Agent. | Revoke | session.revoke | runRemoteSession + scope | cancelSession + requestsWG | RemoteRecoveryAndRevocation | جزئی، درخواست فعال در لحظهٔ لغو تست مستقل ندارد |
| 226 | توقف عملیات در حال اجرا. | Revoke | session.revoke | runRemoteSession + scope | cancelSession + requestsWG | RemoteRecoveryAndRevocation | جزئی، درخواست فعال در لحظهٔ لغو تست مستقل ندارد |
| 227 | پاک‌کردن Credential از حافظه تا حد امکان. | revoke / credential_rejected | remoteCredential | تطبیق فایل و پروفایل | clear + os.Remove | RemoteCredentialIsPrivateAndProfileScoped + RemoteRecoveryAndRevocation | اصلاح، دستگاه آفلاین تا اتصال مجدد و رشته‌های حافظه محدودیت دارند |
| 228 | حذف فایل Token محلی. | revoke / credential_rejected | remoteCredential | تطبیق فایل و پروفایل | clear + os.Remove | RemoteCredentialIsPrivateAndProfileScoped + RemoteRecoveryAndRevocation | اصلاح، دستگاه آفلاین تا اتصال مجدد و رشته‌های حافظه محدودیت دارند |
| 229 | حذف کلید خصوصی محلی. | revoke / credential_rejected | remoteCredential | تطبیق فایل و پروفایل | clear + os.Remove | RemoteCredentialIsPrivateAndProfileScoped + RemoteRecoveryAndRevocation | اصلاح، دستگاه آفلاین تا اتصال مجدد و رشته‌های حافظه محدودیت دارند |
| 230 | پاک‌کردن Credential در صورت دریافت ردشدن قطعی از سرور. | revoke / credential_rejected | remoteCredential | تطبیق فایل و پروفایل | clear + os.Remove | RemoteCredentialIsPrivateAndProfileScoped + RemoteRecoveryAndRevocation | اصلاح، دستگاه آفلاین تا اتصال مجدد و رشته‌های حافظه محدودیت دارند |
| 231 | نمایش نتیجه Revoke در پنل. | RevokeBrowserAgent | DELETE + HTTP 204 | revoke() در Vue | پیام disconnected | admin.accounts.browserAgent.spec.ts | جزئی، لغو سرور قطعی است، حذف محلی رسید ندارد |
| 232 | جلوگیری از استفاده مجدد از Credential قدیمی. | Revoke | DELETE | ServeConnection + sql.ErrNoRows | credential_rejected | BrowserAgentCredentialErrorClassification | جزئی، چرخه کامل DB واقعی آزمون نشده |
| 233 | مستندسازی محدودیت حذف امن فیزیکی فایل در SSD و فایل‌سیستم‌ها. | فایل خصوصی | unlink | محدودیت SSD و snapshot | راهنمای عملیات | بازبینی docs/chatgpt-browser-agent.md | مستند |
| 235 | معیار پایان: پس از Revoke هیچ Credential فعالی روی دستگاه باقی نماند و اتصال قبلی قابل بازیابی نباشد. | revoke / credential_rejected | remoteCredential | تطبیق فایل و پروفایل | clear + os.Remove | RemoteCredentialIsPrivateAndProfileScoped + RemoteRecoveryAndRevocation | اصلاح، دستگاه آفلاین تا اتصال مجدد و رشته‌های حافظه محدودیت دارند |

## ۲۱. تست امنیتی کامل Browser Agent

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 600 | تست Ed25519 Proof of Possession. | remoteProofMessage | Ed25519 + scope | verifyBrowserAgentProof + زمان | ServeConnection | BrowserAgentNonceBoundProofAndIdentitySignatures + BrowserAgentSecurePairing + ReadyBoundToCurrentChallenge | مسیر موجود |
| 601 | تست Nonce Replay. | remoteProofMessage | Ed25519 + scope | verifyBrowserAgentProof + زمان | ServeConnection | BrowserAgentNonceBoundProofAndIdentitySignatures + BrowserAgentSecurePairing + ReadyBoundToCurrentChallenge | مسیر موجود |
| 602 | تست Timestamp Expiration. | remoteProofMessage | Ed25519 + scope | verifyBrowserAgentProof + زمان | ServeConnection | BrowserAgentNonceBoundProofAndIdentitySignatures + BrowserAgentSecurePairing + ReadyBoundToCurrentChallenge | مسیر موجود |
| 603 | تست Account Scope. | remoteProofMessage | Ed25519 + scope | verifyBrowserAgentProof + زمان | ServeConnection | BrowserAgentNonceBoundProofAndIdentitySignatures + BrowserAgentSecurePairing + ReadyBoundToCurrentChallenge | مسیر موجود |
| 604 | تست Profile Scope. | remoteProofMessage | Ed25519 + scope | verifyBrowserAgentProof + زمان | ServeConnection | BrowserAgentNonceBoundProofAndIdentitySignatures + BrowserAgentSecurePairing + ReadyBoundToCurrentChallenge | مسیر موجود |
| 605 | تست Pairing Code یک‌بارمصرف. | CreatePairing | hash + expires_at | FOR UPDATE + DELETE | RowsAffected = 1 | BrowserAgentSecurePairing | جزئی، مصرف مجدد شبیه‌سازی شده، رقابت واقعی باز است |
| 606 | تست انقضای Pairing. | CreatePairing | hash + expires_at | FOR UPDATE + DELETE | RowsAffected = 1 | BrowserAgentSecurePairing | جزئی، مصرف مجدد شبیه‌سازی شده، رقابت واقعی باز است |
| 607 | تست Credential Revocation. | Revoke | session.revoke | runRemoteSession + scope | cancelSession + requestsWG | RemoteRecoveryAndRevocation | جزئی، درخواست فعال در لحظهٔ لغو تست مستقل ندارد |
| 608 | تست WSS و TLS. | browserAgentWebSocketURL | WSS | BrowserAgentConnect | ServeConnection | BrowserAgentWebSocketURL + BrowserAgentSecurePairing | TLS محلی، بدون استقرار پروکسی |
| 609 | تست محدودیت CDP به Loopback. | browserArgs | DevToolsActivePort | devToolsWebSocketURL | dialCDP | BrowserArgsUseLoopbackDevToolsAndPersistentProfile + ReadDevToolsPort | جزئی، آزمون کل مسیر CDP باز است |
| 610 | تست Operation Allowlist. | buildOperationRequest | operationSpecs | validateOperationRequest | fetch | BuildOperationRequestAllowsOnlyTypedContractV1 + OperationHeaderValidationRejectsCallerControlledHeaders + OperationCannotRedirectToAnotherPath | مسیر موجود |
| 611 | تست Header Allowlist. | buildOperationRequest | operationSpecs | validateOperationRequest | fetch | BuildOperationRequestAllowsOnlyTypedContractV1 + OperationHeaderValidationRejectsCallerControlledHeaders + OperationCannotRedirectToAnotherPath | مسیر موجود |
| 612 | تست Path Allowlist. | buildOperationRequest | operationSpecs | validateOperationRequest | fetch | BuildOperationRequestAllowsOnlyTypedContractV1 + OperationHeaderValidationRejectsCallerControlledHeaders + OperationCannotRedirectToAnotherPath | مسیر موجود |
| 613 | تست Redirect و Origin. | Origin / fetchExpression | CheckOrigin + same-origin | redirect error | رد مبدأ نامعتبر | BrowserAgentOrigin + contract.mjs | اصلاح، آزمون Go جدید اجرا نشده |
| 614 | تست دسترسی غیرمجاز به پروفایل دیگر. | remoteCredential | profileID | ensureBoundIdentity + consumeReady | رد پروفایل دیگر | RemoteCredentialIsPrivateAndProfileScoped + ReadyBoundToCurrentChallenge | مسیر موجود |
| 615 | تست عدم خروج Cookie و Session Token از مرورگر. | fetchExpression | projection + filterResponseHeaders | browserAgentResultError | خطای عمومی | contract.mjs + FilterResponseHeadersDropsCookiesAndUnsafeValues + BrowserResultWithoutMessage | جزئی، ممیزی تمامی لاگ‌های محیط واقعی باز است |
| 616 | بررسی Logها برای افشای Token، Cookie و اطلاعات حساس. | fetchExpression | projection + filterResponseHeaders | browserAgentResultError | خطای عمومی | contract.mjs + FilterResponseHeadersDropsCookiesAndUnsafeValues + BrowserResultWithoutMessage | جزئی، ممیزی تمامی لاگ‌های محیط واقعی باز است |
| 618 | معیار پایان: تمام کنترل‌های امنیتی سند با تست اجرایی اثبات شوند، نه صرفاً با وجود کد. | fetchExpression | projection + filterResponseHeaders | browserAgentResultError | خطای عمومی | contract.mjs + FilterResponseHeadersDropsCookiesAndUnsafeValues + BrowserResultWithoutMessage | جزئی، ممیزی تمامی لاگ‌های محیط واقعی باز است |

## ۲۲. تست سازگاری Endpointهای داخلی ChatGPT

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 630 | بررسی Schema واقعی `/api/auth/session`. | fetchExpression | user.id / id | readIdentity | verifyIdentityLocked | contract.mjs | باز، نمونهٔ مصنوعی |
| 631 | بررسی Schema واقعی `/backend-api/me`. | fetchExpression | user.id / id | readIdentity | verifyIdentityLocked | contract.mjs | باز، نمونهٔ مصنوعی |
| 632 | بررسی Schema `/backend-api/models`. | models.list | models[].slug | validCatalog / checkCatalog | ConfirmIdentityBinding | CatalogContract + contract.mjs | اصلاح، ساختار زنده تأیید نشده |
| 633 | بررسی Schema مکالمه `/backend-api/f/conversation`. | conversation.create_stream | MIME و SSE | parseBrowserConversation | ErrUnsupportedUpstream | BrowserConversationRejectsSchemaDrift + ParseSSERequiresExplicitTerminalAndRejectsErrors | جزئی، تغییر پس از بخشی از متن و ساختار زنده باز است |
| 634 | ذخیره Fixtureهای Sanitized. | fixture | testdata/contract.mjs | fetchExpression | Node test | contract.mjs | ۸ آزمون موفق، دادهٔ واقعی پاک‌سازی‌شده در دسترس نبود |
| 635 | ایجاد Contract Test. | fixture | testdata/contract.mjs | fetchExpression | Node test | contract.mjs | ۸ آزمون موفق، دادهٔ واقعی پاک‌سازی‌شده در دسترس نبود |
| 636 | تشخیص تغییر Schema. | conversation.create_stream | MIME و SSE | parseBrowserConversation | ErrUnsupportedUpstream | BrowserConversationRejectsSchemaDrift + ParseSSERequiresExplicitTerminalAndRejectsErrors | جزئی، تغییر پس از بخشی از متن و ساختار زنده باز است |
| 637 | تعریف خطای Unsupported Upstream Version. | conversation.create_stream | MIME و SSE | parseBrowserConversation | ErrUnsupportedUpstream | BrowserConversationRejectsSchemaDrift + ParseSSERequiresExplicitTerminalAndRejectsErrors | جزئی، تغییر پس از بخشی از متن و ساختار زنده باز است |
| 638 | جلوگیری از Ready شدن Agent با پاسخ ناسازگار. | identity + models | ConfirmIdentityBinding | checkCatalog + consumeReady | activateIdentity | CatalogContract + ReadyBoundToCurrentChallenge | جزئی، مکالمه پیش از Ready آزمایش زنده نمی‌شود |
| 639 | مستندسازی محدودیت پایداری API داخلی. | تغییر API | قرارداد داخلی | محدودیت اعتبار | docs/chatgpt-browser-agent.md | بازبینی سند | مستند |
| 641 | معیار پایان: تغییر Endpoint یا Schema باعث خرابی خاموش، شناسایی اشتباه هویت یا ارسال درخواست ناقص نشود. | conversation.create_stream | MIME و SSE | parseBrowserConversation | ErrUnsupportedUpstream | BrowserConversationRejectsSchemaDrift + ParseSSERequiresExplicitTerminalAndRejectsErrors | جزئی، تغییر پس از بخشی از متن و ساختار زنده باز است |

## ۲۴. رفع تمام خطاهای Linter

| خط | الزام | تولیدکننده | اتصال داده | اعتبارسنج | پذیرش یا رد | شاهد آزمون | نتیجه |
|---|---|---|---|---|---|---|---|
| 673 |   errcheck        ۱۰       | errcheck | attachments.go و remote.go | بررسی نوع و خطا | بازگشت کنترل‌شده | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 674 |   gofmt           ۳        | gofmt | فایل‌های Go | بررسی قالب | lint | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 675 |   gosec           ۳        | XDG_DATA_HOME | installHandler | filepath.IsLocal + os.OpenRoot | Rename | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 676 |   staticcheck     ۶        | staticcheck | validBrowserAgentProfile و خطاها | QF1001 / ST1005 | lint | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 677 |   unused          ۱        | unused | validateRequest حذف شد | validateOperationRequest | عملیات مجاز | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 682 | دریافت گزارش کامل Linter از آخرین CI. | گزارش 151121177478 | ۲۳ مورد | بررسی گزارش کامل | 152002403837 | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 683 | اصلاح تک‌تک موارد. | اصلاحات PR | .golangci.yml | max-same-issues = 0 | صفر مورد در مبنا | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 684 | بررسی هشدارهای G703 در Launcher. | Launcher | os.OpenRoot | مسیر محلی زیر home | فایل desktop | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 685 | عدم استفاده از Suppression بدون دلیل مستند. | پیکربندی lint | قواعد قبلی | بدون suppression جدید | گزارش کامل | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 686 | اجرای `gofmt`. | کد Go | gofmt -d | اصلاح قالب | golangci-lint | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 687 | اجرای `golangci-lint`. | backend | .golangci.yml | golangci-lint | 0 issues | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 688 | اجرای Backend Tests. | backend | go test | tags=unit | success | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 689 | اجرای Frontend Tests. | frontend | typecheck + critical vitest | ۳۲ فایل | ۶۵۸ موفق | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 690 | اجرای Integration Tests. | backend | go test | tags=integration | success | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 691 | اجرای Security Scan. | Security Scan | backend + frontend | دو job | success | Security Scan 49387490078 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 692 | بررسی مجدد تمام Workflowها روی Commit نهایی. | PR4 | SHA مبنا | CI + Security Scan | ۷ job موفق | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |
| 694 | معیار پایان: تمام Jobهای اجباری CI سبز باشند. | تغییرات جدید | GitHub Actions | ارزیابی روی SHA جدید | منتظر نماندیم | CI 49387489902 | مبنای قبلی موفق، اجرای جدید بررسی نشده |

## نمایهٔ آزمون‌ها

برای نام‌های کوتاه جدول، پیشوند Test را نیز در نظر بگیرید.

- [TestBrowserAgentCredentialErrorClassification](../backend/internal/service/chatgpt_browser_agent_test.go)
- [TestBrowserAgentNonceBoundProofAndIdentitySignatures](../backend/internal/service/chatgpt_browser_agent_test.go)
- [TestBrowserAgentOrigin](../backend/internal/handler/browser_agent_origin_test.go)
- [TestBrowserAgentPendingAndChallengeStates](../backend/internal/service/browser_agent_transport_test.go)
- [TestBrowserAgentResultErrorPreservesUpstreamStatus](../backend/internal/service/chatgpt_browser_agent_test.go)
- [TestBrowserAgentSecurePairing](../backend/internal/service/browser_agent_transport_test.go)
- [TestBrowserAgentWebSocketURL](../backend/internal/pkg/chatgptbrowseragent/remote_test.go)
- [TestBrowserArgsUseLoopbackDevToolsAndPersistentProfile](../backend/internal/pkg/chatgptbrowseragent/agent_test.go)
- [TestBrowserConversationRejectsSchemaDrift](../backend/internal/service/browser_agent_transport_test.go)
- [TestBrowserIdentityRestartAndRotation](../backend/internal/service/chatgpt_browser_agent_test.go)
- [TestBrowserResultWithoutMessage](../backend/internal/service/browser_agent_transport_test.go)
- [TestBuildOperationRequestAllowsOnlyTypedContractV1](../backend/internal/pkg/chatgptbrowseragent/agent_test.go)
- [TestCatalogContract](../backend/internal/pkg/chatgptbrowseragent/contract_test.go)
- [TestConfirmationBoundToObservation](../backend/internal/service/chatgpt_browser_agent_test.go)
- [TestCumulativeOperationLimits](../backend/internal/pkg/chatgptbrowseragent/contract_test.go)
- [TestFilterResponseHeadersDropsCookiesAndUnsafeValues](../backend/internal/pkg/chatgptbrowseragent/agent_test.go)
- [TestGatewayCancelsOversizedStream](../backend/internal/service/browser_agent_transport_test.go)
- [TestGatewayClassificationDoesNotExposeDetails](../backend/internal/pkg/chatgptbrowseragent/contract_test.go)
- [TestOperationCannotRedirectToAnotherPath](../backend/internal/pkg/chatgptbrowseragent/contract_test.go)
- [TestOperationHeaderValidationRejectsCallerControlledHeaders](../backend/internal/pkg/chatgptbrowseragent/agent_test.go)
- [TestParseSSERequiresExplicitTerminalAndRejectsErrors](../backend/internal/pkg/chatgptweb/client_test.go)
- [TestReadDevToolsPort](../backend/internal/pkg/chatgptbrowseragent/agent_test.go)
- [TestReadyBoundToCurrentChallenge](../backend/internal/service/browser_agent_transport_test.go)
- [TestRemoteCredentialIsPrivateAndProfileScoped](../backend/internal/pkg/chatgptbrowseragent/remote_test.go)
- [TestRemoteHandshakeErrorClassification](../backend/internal/pkg/chatgptbrowseragent/remote_test.go)
- [TestRemoteRecoveryAndRevocation](../backend/internal/pkg/chatgptbrowseragent/reconnect_test.go)
- [contract.mjs](../backend/internal/pkg/chatgptbrowseragent/testdata/contract.mjs)
- [آزمون API پنل](../frontend/src/api/__tests__/admin.accounts.browserAgent.spec.ts)
