; Makes dist\Barq-Setup.exe out of dist\Barq, with Inno Setup 7. scripts\build.ps1
; starts it and gives the version.
;
; Barq is installed for one user and without an administrator, because it puts
; its own updates in place later and so must be able to write to its folder.
; What Windows and the browsers have been told is taken back by Barq.exe itself
; (setup_windows.go).

#ifndef Version
  #error scripts\build.ps1 gives the version
#endif
#ifndef Files
  #define Files "..\dist\Barq"
#endif
#ifndef Page
  #define Page ""
#endif
#ifdef Test
  #define Name "Barq test"
  #define Id "{{1D5C8A77-2B64-4E0A-9C35-F0B7E6A4D981}"
#else
  #define Name "Barq"
  #define Id "{{6B0E4C1D-93A7-4F5C-8E21-7D5A0B9C3F42}"
#endif

[Setup]
AppId={#Id}
AppName={#Name}
AppVersion={#Version}
AppVerName={#Name} {#Version}
AppPublisher=The Barq authors
AppPublisherURL={#Page}
AppSupportURL={#Page}
AppUpdatesURL={#Page}
VersionInfoVersion={#Version}.0
VersionInfoDescription={#Name} Setup
VersionInfoCopyright=© 2026 The Barq authors
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
DefaultDirName={autopf}\{#Name}
DisableDirPage=auto
DisableProgramGroupPage=yes
DisableReadyPage=yes
UninstallDisplayName={#Name}
UninstallDisplayIcon={app}\Barq.exe
CloseApplications=yes
RestartApplications=no
SetupMutex=BarqSetup
SetupLogging=yes
WizardStyle=modern dynamic
WizardImageFile=..\build\setup\side.png
WizardImageFileDynamicDark=..\build\setup\side.png
WizardSmallImageFile=..\build\setup\mark-*.png
WizardSmallImageFileDynamicDark=..\build\setup\mark-*.png
SetupIconFile=..\build\icon.ico
Compression=lzma2/max
SolidCompression=yes
OutputDir=..\dist
OutputBaseFilename=Barq-Setup

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ar"; MessagesFile: "compiler:Languages\Arabic.isl"

[Messages]
en.SelectDirLabel3=[name] will be installed into this folder, for your user account only.
en.SelectDirBrowseLabel=Click Next to go on, or Browse to choose another folder.
en.WizardSelectTasks=Shortcuts
en.SelectTasksDesc=[name] is always in the Start menu.
en.SelectTasksLabel2=Choose what else you want, then click Install.
en.FinishedHeadingLabel=[name] is installed
en.FinishedLabel=You'll find it in the Start menu. To connect your browser, open Barq's settings and choose Browser.
en.FinishedLabelNoIcons=To connect your browser, open Barq's settings and choose Browser.
en.ConfirmUninstall=Remove %1 from this computer? The files you have downloaded stay.
en.UninstalledAll=%1 has been removed. If you added its extension to a browser, remove it there too.
ar.SetupWindowTitle=تثبيت برق
ar.UninstallAppFullTitle=إزالة برق
ar.ExitSetupTitle=الخروج من التثبيت
ar.ExitSetupMessage=لم يكتمل التثبيت. إن خرجت الآن فلن يُثبَّت برق.%n%nيمكنك فتح هذا الملف مرة أخرى في أي وقت.%n%nهل تريد الخروج؟
ar.ButtonOK=حسنًا
ar.ButtonCancel=إلغاء
ar.SelectLanguageTitle=لغة التثبيت
en.SelectLanguageLabel=Choose the language. / اختر اللغة.
ar.SelectLanguageLabel=اختر اللغة. / Choose the language.
ar.WizardSelectDir=مكان التثبيت
ar.SelectDirDesc=أين تريد تثبيت برق؟
ar.SelectDirLabel3=سيُثبَّت برق في هذا المجلد، لحسابك وحده.
ar.SelectDirBrowseLabel=اضغط «التالي» للمتابعة، أو «استعراض» لاختيار مجلد آخر.
ar.DiskSpaceMBLabel=يحتاج إلى [mb] MB على الأقل من المساحة الفارغة.
ar.WizardSelectTasks=الاختصارات
ar.SelectTasksDesc=ستجد برق دائمًا في قائمة ابدأ.
ar.SelectTasksLabel2=اختر ما تريده أيضًا، ثم اضغط «تثبيت».
ar.WizardPreparing=التجهيز للتثبيت
ar.PreparingDesc=لحظات ويبدأ تثبيت برق.
ar.CannotContinue=لا يمكن المتابعة. اضغط «إلغاء» للخروج.
ar.WizardInstalling=جارٍ التثبيت
ar.InstallingLabel=انتظر قليلًا حتى يُثبَّت برق على جهازك.
ar.StatusExtractFiles=تُنسخ الملفات...
ar.StatusCreateIcons=تُنشأ الاختصارات...
ar.StatusSavingUninstall=تُحفظ معلومات الإزالة...
ar.StatusRunProgram=اللمسات الأخيرة...
ar.FinishedHeadingLabel=تم تثبيت برق
ar.FinishedLabel=ستجده في قائمة ابدأ. ولربط المتصفح، افتح إعدادات برق ثم «المتصفح».
ar.FinishedLabelNoIcons=لربط المتصفح، افتح إعدادات برق ثم «المتصفح».
ar.ClickFinish=اضغط «إنهاء» لإغلاق هذه النافذة.
ar.ConfirmUninstall=هل تريد إزالة برق من هذا الجهاز؟ الملفات التي نزّلتها تبقى.
ar.WizardUninstalling=إزالة برق
ar.UninstallStatusLabel=انتظر قليلًا حتى يُزال برق من جهازك.
ar.StatusUninstalling=يُزال برق...
ar.UninstalledAll=تمت إزالة برق. إن كنت أضفت إضافته إلى المتصفح، فاحذفها من هناك أيضًا.
ar.UninstalledMost=تمت إزالة برق، وبقيت بعض الملفات. يمكنك حذفها بنفسك.

[CustomMessages]
en.CreateDesktopIcon=Shortcut on the &desktop
en.LaunchProgram=Open %1
en.Newer=A newer version of Barq is already installed here. To go back to this one, remove Barq in Windows' settings first. Your list and settings can stay.
en.StillOpen=Barq is still open. Quit it from its icon next to the clock, then start this setup again.
en.BadFolder=Barq can't write to this folder, so it couldn't update itself there. Please choose another one.
en.KeepTitle=Keep your list and settings?
en.KeepText=The files you have downloaded stay in any case.
en.Keep=Keep them%nThey are there again if you reinstall Barq.
en.Erase=Delete them%nThe list, the settings and saved passwords are removed.
ar.CreateDesktopIcon=اختصار على &سطح المكتب
ar.LaunchProgram=افتح برق الآن
ar.Newer=يوجد هنا إصدار أحدث من برق. إن أردت الرجوع إلى هذا الإصدار، فأزل برق أولًا من إعدادات ويندوز. ويمكن أن تبقى قائمتك وإعداداتك.
ar.StillOpen=برق ما زال مفتوحًا. أغلقه من أيقونته بجوار الساعة، ثم افتح هذا الملف مرة أخرى.
ar.BadFolder=لا يستطيع برق الكتابة في هذا المجلد، فلن يقدر على تحديث نفسه فيه. اختر مجلدًا آخر.
ar.KeepTitle=هل تُبقي قائمتك وإعداداتك؟
ar.KeepText=الملفات التي نزّلتها تبقى في الحالتين.
ar.Keep=أبقِها%nتجدها كما هي إن ثبّت برق مرة أخرى.
ar.Erase=احذفها%nتُحذف القائمة والإعدادات وكلمات المرور المحفوظة.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"

[InstallDelete]
; An older version may have files there that this one no longer has.
Type: filesandordirs; Name: "{app}\extension"; Check: WasHere
Type: filesandordirs; Name: "{app}\yt-dlp"; Check: WasHere

[Files]
; First, because it is needed before the others: see PrepareToInstall.
Source: "{#Files}\Barq.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Files}\*"; Excludes: "\Barq.exe,\yt-dlp.exe,\.barq-*,*~"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\{#Name}"; Filename: "{app}\Barq.exe"
Name: "{autodesktop}\{#Name}"; Filename: "{app}\Barq.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\Barq.exe"; Parameters: "--lang {language}"; Description: "{cm:LaunchProgram,{#Name}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
Type: dirifempty; Name: "{app}"

[Code]
function Barq(const Exe, Args: String): Boolean;
var
  Code: Integer;
begin
  Result := Exec(Exe, Args, '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
  if not Result then
    Log(Format('%s %s: %d', [Exe, Args, Code]));
end;

function WasHere: Boolean;
begin
  Result := FileExists(ExpandConstant('{app}\Barq.exe'));
end;

{ Barq can write to a folder if one can be made in the nearest that exists. }
function CanWrite(const Folder: String): Boolean;
var
  Near: String;
begin
  Near := Folder;
  while not DirExists(Near) and (ExtractFileDir(Near) <> Near) do
    Near := ExtractFileDir(Near);
  Near := AddBackslash(Near) + '.barq-setup';
  Result := CreateDir(Near);
  if Result then
    RemoveDir(Near);
end;

function NextButtonClick(Page: Integer): Boolean;
begin
  Result := True;
  if (Page = wpSelectDir) and
     (not CanWrite(WizardDirValue) or (CompareText(WizardDirValue, ExpandConstant('{localappdata}\Barq')) = 0)) then
  begin
    SuppressibleMsgBox(CustomMessage('BadFolder'), mbError, MB_OK, IDOK);
    Result := False;
  end;
end;

procedure CurPageChanged(Page: Integer);
begin
  if Page = wpSelectTasks then
    WizardForm.NextButton.Caption := SetupMessage(msgButtonInstall);
end;

{ A Barq that is open has to end first, also one from another folder: there is
  only ever one at a time. The new Barq.exe knows how to ask the old one. }
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Here, Ours: Int64;
begin
  Result := '';
  if GetPackedVersion(ExpandConstant('{app}\Barq.exe'), Here) and StrToVersion('{#Version}.0', Ours) and
     (ComparePackedVersion(Here, Ours) > 0) then
  begin
    Result := CustomMessage('Newer');
    Exit;
  end;
  ExtractTemporaryFile('Barq.exe');
  if not Barq(ExpandConstant('{tmp}\Barq.exe'), '--quit "' + ExpandConstant('{app}') + '"') then
    Result := CustomMessage('StillOpen');
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  Args: String;
begin
  if Step <> usUninstall then
    Exit;
  Args := '--uninstall';
  if not UninstallSilent then
    if TaskDialogMsgBox(CustomMessage('KeepTitle'), CustomMessage('KeepText'),
         mbConfirmation, MB_YESNO, [CustomMessage('Keep'), CustomMessage('Erase')], 0) = IDNO then
      Args := Args + ' --erase';
  Barq(ExpandConstant('{app}\Barq.exe'), Args);
end;
