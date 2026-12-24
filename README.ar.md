<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/logo-ar-on-dark.svg">
    <img src="brand/logo-ar-on-light.svg" alt="برق" width="250">
  </picture>
</p>

<p align="center" dir="rtl">
  مدير تنزيلات سريع ومجاني لويندوز.<br>
  <a href="https://github.com/3delmohsen/barq/releases/latest/download/Barq-Setup.exe"><b>تنزيل</b></a> &nbsp;
  <a href="https://3delmohsen.github.io/barq/">الموقع</a> &nbsp;
  <a href="README.md">English</a>
</p>

<p align="center">
  <a href="https://github.com/3delmohsen/barq/releases/latest"><img src="https://img.shields.io/github/v/release/3delmohsen/barq?label=release&color=f5b81c" alt="أحدث إصدار"></a>
  <a href="https://github.com/3delmohsen/barq/actions/workflows/check.yml"><img src="https://github.com/3delmohsen/barq/actions/workflows/check.yml/badge.svg?branch=main" alt="الفحص التلقائي"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0-46577a" alt="الرخصة: GPL-3.0"></a>
  <img src="https://img.shields.io/badge/Windows-11%20x64-46577a" alt="ويندوز 11، 64 بت">
</p>

![نافذة برق وفيها ثلاثة ملفات تُنزَّل في الوقت نفسه](docs/images/ar-window.png)

<div dir="rtl">

برق يقسم الملف على عدة اتصالات، ويكمله بعد الانقطاع، ويأخذ التنزيلات والفيديو والتورنت من متصفحك. واجهته بالعربية والإنجليزية، وفاتحة وداكنة، وبلا إعلانات.

## ماذا يفعل

- **الملفات.** يقسم الملف أثناء التنزيل: الاتصال الذي ينتهي يأخذ نصف أكبر جزء باقٍ. ويزيد الاتصالات ما دامت السرعة تزيد فقط. يعمل مع HTTP وHTTPS وFTP.
- **الاستكمال.** بعد انقطاع الشبكة، أو إعادة التشغيل، أو انتهاء صلاحية الرابط: أعطه رابطًا جديدًا ويكمل من المكان نفسه.
- **المتصفح.** إضافة لكروم وإيدج تسلّم التنزيلات وتضع زرًا على الفيديو: تختار الجودة من الصفحة نفسها فيبدأ التنزيل. وإن لم يستلم برق الملف، يكمله المتصفح.
- **الفيديو.** بث HLS وDASH غير المحمي، ويوتيوب والمواقع المشابهة وقوائم التشغيل بمساعدة [yt-dlp](https://github.com/yt-dlp/yt-dlp).
- **التورنت.** روابط magnet وملفات التورنت، وتختار ما تريده من الملفات.
- **الموبايل.** امسح رمزًا وتابع القائمة من هاتفك على الشبكة نفسها.
- **والباقي.** طوابير ومواعيد وحدود للسرعة، وجمع ملفات موقع كامل، وبروكسي وملفات PAC، ودخول Basic وDigest وNTLM وNegotiate، والتحقق من سلامة الملف.

## متى يكون أسرع، ومتى لا

اتصال واحد أمام برق، مع خادم على الجهاز نفسه (`go run ./cmd/bench`):

| الخادم | اتصال واحد | برق |
|---|---|---|
| 5 MB/s لكل اتصال، 100 MB | 20.1 ث | 2.3 ث |
| 5 MB/s لكل اتصال وبحد أقصى 4 اتصالات، 60 MB | 12.0 – 12.1 ث | 3.2 – 3.3 ث |
| يقطع كل اتصال بعد 20 MB، 100 MB | يفشل | 0.5 – 0.7 ث |
| بلا حد للسرعة، 400 MB | من 1.2 إلى 2.2 ث | من 1.3 إلى 1.8 ث |
| بلا حد للسرعة، 1500 MB | من 4.4 إلى 8.2 ث | من 7.6 إلى 9.4 ث |

إذا كان اتصال واحد يملأ خطك، فلا مكسب. وعلى خط أسرع كثيرًا من 1 جيجابت قد يسبق الاتصال الواحد.

## التثبيت

1. نزّل [Barq-Setup.exe](https://github.com/3delmohsen/barq/releases/latest/download/Barq-Setup.exe) وافتحه. البرنامج بلا شهادة توقيع مدفوعة، فقد يحذرك ويندوز: اختر **More info** ثم **Run anyway**. يُثبَّت لحسابك وحده، ولا يطلب صلاحيات المدير.
2. افتح برق من قائمة ابدأ.
3. من إعدادات برق، صفحة **المتصفح** فيها خطوات ربط كروم أو إيدج.

ولاستخدام برق بلا تثبيت، فُكّ [Barq-windows-x64.zip](https://github.com/3delmohsen/barq/releases/latest/download/Barq-windows-x64.zip) في مكان ثابت، وافتح `Barq.exe` من هناك.

صُنع واختُبر على ويندوز 11، نسخة 64 بت. وهناك شيئان اختياريان يجب أن يكونا على جهازك: [ffmpeg](https://ffmpeg.org) لدمج الفيديو الذي يصل صوته منفصلًا (أغلب الجودات العالية)، و[Node.js](https://nodejs.org) أو [Deno](https://deno.com)، وبدونهما يعرض يوتيوب جودات أقل.

يسأل برق موقع GitHub مرة في اليوم عن إصدار جديد، ويخبرك فقط. كل تحديث موقّع، وبرق يرفض غير الموقّع. ويمكنك إيقاف السؤال.

## ما لا يفعله

لا ينزّل الفيديو المحمي (DRM) ولا البث المباشر. نزّل فقط ما يحق لك تنزيله.

## ابنِه بنفسك

ملف [CONTRIBUTING.md](CONTRIBUTING.md) فيه ما تحتاج إليه، وبعده أمر واحد:

</div>

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
```

<div dir="rtl">

## الترخيص

الكود تحت [رخصة GNU العمومية، الإصدار 3](LICENSE). الاسم واللوجو ليسا جزءًا منها: إذا غيّرت البرنامج ونشرته، فأعطه اسمًا وأيقونة خاصين به ([التفاصيل](brand/README.md)). وبرق مبني على عمل آخرين، وأسماؤهم كلها في `licenses.txt` مع كل إصدار.

[ما الجديد في كل إصدار](CHANGELOG.md)، و[كيف تساعد](CONTRIBUTING.md)، و[الخصوصية](PRIVACY.md)، و[الإبلاغ عن مشكلة أمنية](SECURITY.md).

</div>
