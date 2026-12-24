برق - مدير تنزيلات لويندوز (0.8.0)
English below

التشغيل
1. إن ثبّتّه بملف Barq-Setup.exe، فستجده في قائمة ابدأ.
   وإن نزّلت ملف ZIP، فُكّه في مكان ثابت، وافتح Barq.exe من مستكشف الملفات.
2. البرنامج بلا شهادة توقيع مدفوعة، فقد يحذرك ويندوز أول مرة.
   اختر More info ثم Run anyway.

ربط المتصفح (كروم أو إيدج)
1. افتح برق مرة واحدة على الأقل.
2. إعدادات برق > المتصفح: افتح منها صفحة الإضافات، وفعّل "وضع مطوّر البرامج".
3. اسحب مجلد extension إلى الصفحة.
4. لا تنقل المجلد بعد ذلك. إن نقلته فافتح برق مرة، وركّب الإضافة من مكانها الجديد.
فايرفوكس يحتاج إلى نسخة من الإضافة عليها توقيع موزيلا (ملف .xpi).

التحديث
من 0.6.0: إعدادات برق > عن برق > البحث عن إصدار جديد.
من نسخة أقدم: أغلق برق من أيقونته بجوار الساعة، وضع الملفات الجديدة مكان القديمة في المجلد نفسه.
تبقى القائمة والإعدادات كما هي. ومن 0.4.1 أو أقدم، حدّث الإضافة أيضًا بعلامة التحديث في صفحة الإضافات.

فيديو يوتيوب والمواقع المشابهة
الصق رابط الفيديو أو قائمة التشغيل في برق، ثم اختر الجودة أو الصوت وحده. أو اضغط زر برق على الفيديو واختر الجودة من الصفحة نفسها.
- الجودات العالية تحتاج إلى ffmpeg على الجهاز، لأن صوتها يصل منفصلًا.
- كل جودات يوتيوب تحتاج إلى Node.js أو Deno على الجهاز.
- برق لا يستخدم حسابك في هذه المواقع، فلا ينزّل الفيديو الخاص.
- المواقع تتغير. إن توقف يوتيوب بعد فترة، فنزّل أحدث yt-dlp_win.zip من
  https://github.com/yt-dlp/yt-dlp/releases وضع محتواه مكان محتوى المجلد yt-dlp.

التورنت
الصق رابط magnet، أو اسحب ملف .torrent إلى النافذة، ثم اختر الملفات.
- التورنت يتصل بأجهزة أشخاص آخرين مباشرة ولا يمر بالبروكسي، فيظهر لهم عنوان IP الخاص بك.
- أثناء التنزيل فقط يُرفع إليهم جزء من الملف. تغيّر سرعته أو توقفه من إعدادات التنزيل.
- لتفتح روابط magnet في برق مباشرة: إعدادات برق > التنزيل > فتح التورنت ببرق.

الموبايل
إعدادات برق > الموبايل، ثم امسح الرمز بالكاميرا. استخدمه على شبكة البيت فقط، فالاتصال غير مشفر.
إن لم تفتح الصفحة وعلى الكمبيوتر VPN، فجرّب إغلاقه.

إن كان عندك مدير تنزيلات آخر
إضافته قد تأخذ التنزيل قبل برق. عطّلها في المتصفح الذي تستخدم فيه برق.

الإزالة
إن ثبّتّه بملف Barq-Setup.exe: إعدادات ويندوز > التطبيقات > Barq > إلغاء التثبيت. ثم احذف الإضافة من المتصفح.
وإن كان من ملف ZIP:
1. أوقف من الإعدادات "التشغيل مع بدء ويندوز" و"فتح التورنت ببرق" إن كانا مفعّلين.
2. أغلق برق من أيقونته بجوار الساعة، واحذف الإضافة من المتصفح.
3. احذف هذا المجلد، والمجلد %LOCALAPPDATA%\Barq

نزّل فقط ما يحق لك تنزيله. برق لا ينزّل الفيديو المحمي (DRM) ولا البث المباشر.


Barq - a download manager for Windows (0.8.0)

Start
1. If you installed it with Barq-Setup.exe, it is in the Start menu.
   If you have the ZIP file, unpack it somewhere permanent and open Barq.exe.
2. Barq has no paid signing certificate, so Windows may warn you the first time.
   Choose More info, then Run anyway.

Connect your browser (Chrome or Edge)
1. Open Barq at least once.
2. Barq's settings > Browser: open the extensions page from there and turn on "Developer mode".
3. Drag the folder "extension" onto that page.
4. Leave the folder where it is. If you do move it, open Barq once and add the extension from its new place.
Firefox needs a copy of the extension that Mozilla has signed (an .xpi file).

Update
From 0.6.0: Barq's settings > About Barq > Look for a new version.
From an older one: quit Barq from its icon next to the clock and put the new files over the old ones.
Your list and settings stay. From 0.4.1 or older, also reload the extension on the extensions page.

YouTube and similar sites
Paste the link of a video or a playlist, then choose a quality or the sound alone. Or press Barq's button on the video and choose in the page itself.
- High qualities need ffmpeg on your PC, because their sound comes separately.
- All of YouTube's qualities need Node.js or Deno on your PC.
- Barq doesn't use your account on these sites, so private videos can't be downloaded.
- Sites change. If YouTube stops working one day, get the newest yt-dlp_win.zip from
  https://github.com/yt-dlp/yt-dlp/releases and put its content in place of what is in the folder yt-dlp.

Torrents
Paste a magnet link or drop a .torrent file on the window, then choose the files.
- Torrents connect straight to other people's computers and not through the proxy, so they see your IP address.
- While it downloads, and only then, a part is uploaded to them. The download settings limit it or turn it off.

Phone
Barq's settings > Phone, then scan the code. Use it on your home network only: the connection isn't encrypted.

Remove
If you installed it with Barq-Setup.exe: Windows' settings > Apps > Barq > Uninstall. Then remove the extension from the browser.
If you have the ZIP file:
1. In the settings turn off "Start with Windows" and "Open torrents with Barq" if they are on.
2. Quit Barq from its icon next to the clock and remove the extension from the browser.
3. Delete this folder and the folder %LOCALAPPDATA%\Barq

Barq is free software under the GNU GPL, version 3 (LICENSE.txt). licenses.txt lists what it is built on.
Download only what you have the right to download. Barq doesn't download protected (DRM) video or live streams.
