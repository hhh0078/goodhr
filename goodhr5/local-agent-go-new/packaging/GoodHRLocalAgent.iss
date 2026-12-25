; 文件作用说明：使用 Inno Setup 生成 Windows x64 GoodHR 本地程序安装器。
#define MyAppName "GoodHR Local Agent"
#ifndef MyAppVersion
#define MyAppVersion "6"
#endif
#ifndef MyEnvironmentSuffix
#define MyEnvironmentSuffix ""
#endif
#define MyAppExeName "goodhr-local-agent.exe"
#define MyPackageDir "..\release\goodhr-local-agent-v" + MyAppVersion + MyEnvironmentSuffix + "-windows-x64"
#define MyLogoFile "..\assets\goodhr-logo.ico"

[Setup]
AppId={{A7F8D98D-9D3D-47E7-A1F6-50F333A1F6D2}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher=GoodHR
DefaultDirName={localappdata}\Programs\GoodHRLocalAgent
UsePreviousAppDir=yes
DefaultGroupName=GoodHR
DisableProgramGroupPage=yes
; 每次安装默认勾选桌面快捷方式，不沿用上一次安装的任务选择。
UsePreviousTasks=no
OutputDir=..\release
OutputBaseFilename=GoodHR-Local-Agent-Setup-v{#MyAppVersion}{#MyEnvironmentSuffix}-windows-x64
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=no
RestartApplications=no
SetupIconFile={#MyLogoFile}
UninstallDisplayIcon={app}\goodhr-logo.ico
WizardSmallImageFile=..\assets\goodhr-logo-transparent-512.png

[Languages]
Name: "chinesesimplified"; MessagesFile: "ChineseSimplified.isl"

[Dirs]
Name: "{app}\data"; Flags: uninsneveruninstall

[InstallDelete]
; 升级前删除旧 Worker，避免新 Go 主程序混用旧 TypeScript 产物。
Type: filesandordirs; Name: "{app}\worker"

[Files]
Source: "{#MyPackageDir}\goodhr-local-agent.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyPackageDir}\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyPackageDir}\build-info.json"; DestDir: "{app}"; Flags: ignoreversion
; 一并安装本地 Word 解析组件的许可证与版权说明。
Source: "{#MyPackageDir}\licenses\*"; DestDir: "{app}\licenses"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#MyPackageDir}\worker\*"; DestDir: "{app}\worker"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#MyLogoFile}"; DestDir: "{app}"; DestName: "goodhr-logo.ico"; Flags: ignoreversion

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "快捷方式："

[Icons]
Name: "{autoprograms}\GoodHR Local Agent"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\goodhr-logo.ico"
Name: "{autodesktop}\GoodHR Local Agent"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\goodhr-logo.ico"; Tasks: desktopicon

[Run]
; postinstall 让手动安装完成页默认勾选立即运行；不使用 skipifsilent，保证自动更新结束后也会重新启动。
Filename: "{app}\{#MyAppExeName}"; Description: "安装完成后立即运行 GoodHR 小助手"; Flags: nowait postinstall

[Code]
const
  MinInstallMB = 2048;
  PreferredInstallMB = 3072;
  DriveOrder = 'DBEAFGHIJKLMNOPQRSTUVWXYZC';
  FixedDrive = 3;

// DriveType 读取 Windows 盘符类型，自动选盘只使用本地固定磁盘。
function DriveType(Root: String): Cardinal;
  external 'GetDriveTypeW@kernel32.dll stdcall';

// CreateProbeFile 让 Windows 独占创建一个空临时文件，不覆盖已有文件。
function CreateProbeFile(Dir, Prefix: String; Unique: Cardinal; Buffer: String): Cardinal;
  external 'GetTempFileNameW@kernel32.dll stdcall';

// CanWriteInstallDir 测试实际目录的写入权限，只移除本次探测创建的文件和空目录。
function CanWriteInstallDir(Dir: String): Boolean;
var
  Created: Boolean;
  Buffer: String;
begin
  Result := False;
  Created := not DirExists(Dir);
  if Created and not ForceDirectories(Dir) then Exit;
  try
    Buffer := StringOfChar(' ', 260);
    if CreateProbeFile(Dir, 'GHR', 0, Buffer) <> 0 then
      Result := DeleteFile(Copy(Buffer, 1, Pos(#0, Buffer) - 1));
  finally
    if Created then RemoveDir(Dir);
  end;
end;

// CheckInstallDir 从最近的已有目录查询当前用户可用空间，避免用系统盘代替安装盘。
function CheckInstallDir(Dir: String; var FreeMB: Int64): String;
var
  Root, Existing, Parent: String;
  FreeBytes, TotalBytes: Int64;
begin
  FreeMB := 0;
  Root := AddBackslash(ExtractFileDrive(Dir));
  Result := '请选择可写入的本地硬盘，至少需要 2 GB 可用空间。';
  if (Length(Root) <> 3) or (DriveType(Root) <> FixedDrive) then Exit;
  Existing := RemoveBackslashUnlessRoot(Dir);
  Result := '没能读取 ' + Root + ' 的可用空间，请检查磁盘和目录权限后重试。';
  while not DirExists(Existing) do begin
    Parent := ExtractFileDir(Existing);
    if (Parent = '') or (Parent = Existing) then Exit;
    Existing := Parent;
  end;
  if not GetSpaceOnDisk64(Existing, FreeBytes, TotalBytes) then Exit;
  FreeMB := FreeBytes div 1048576;
  if FreeMB < MinInstallMB then begin
    Result := Copy(Root, 1, 1) + ' 盘空间不足。当前可用 ' + IntToStr(FreeMB) +
      ' MB，安装至少需要 2 GB，请再清理 ' + IntToStr(MinInstallMB - FreeMB) + ' MB 后重试。';
    Exit;
  end;
  Result := '无法写入 ' + Dir + '，请检查目录权限后重试。';
  if CanWriteInstallDir(Dir) then Result := '';
end;

// GetDefaultInstallDir 优先选第一个至少有 3 GB 的盘；仅在没有此类盘时使用 2 GB 以上的备选。
function GetDefaultInstallDir: String;
var
  I: Integer;
  Root, Candidate, Reason: String;
  FreeMB: Int64;
begin
  Result := '';
  for I := 1 to Length(DriveOrder) do begin
    Root := Copy(DriveOrder, I, 1) + ':\';
    Candidate := Root + 'GoodHRLocalAgent';
    if (Root = 'C:\') and (CompareText(ExtractFileDrive(ExpandConstant('{localappdata}')), 'C:') = 0) then
      Candidate := ExpandConstant('{localappdata}\Programs\GoodHRLocalAgent');
    Reason := CheckInstallDir(Candidate, FreeMB);
    if Reason = '' then begin
      if FreeMB >= PreferredInstallMB then begin
        Result := Candidate;
        Exit;
      end;
      if Result = '' then Result := Candidate;
    end;
  end;
end;

// HasExplicitInstallDir 保留命令行明确指定的安装位置，静默更新也必须通过空间检查。
function HasExplicitInstallDir: Boolean;
var
  I: Integer;
begin
  Result := True;
  for I := 1 to ParamCount do
    if CompareText(Copy(ParamStr(I), 1, 5), '/DIR=') = 0 then Exit;
  Result := False;
end;

// InitializeWizard 仅首次安装自动选盘；升级固定原目录，避免把现有账号数据留在旧盘。
procedure InitializeWizard;
var
  Target, Reason: String;
  FreeMB: Int64;
begin
  // 通过小助手更新时，/DIR 指向正在使用的目录，优先于可能过时的注册表记录。
  if HasExplicitInstallDir then
    Target := WizardDirValue
  else
    Target := WizardForm.PrevAppDir;
  Reason := '';
  if Target <> '' then
    Reason := CheckInstallDir(Target, FreeMB)
  else begin
    Target := GetDefaultInstallDir;
    if Target = '' then
      Reason := '没找到可写入且剩余至少 2 GB 的本地硬盘。请清理空间或检查写入权限后重新安装。';
  end;
  if Reason <> '' then begin
    Log(Reason);
    SuppressibleMsgBox(Reason, mbError, MB_OK, IDOK);
    Abort;
  end;
  WizardForm.DirEdit.Text := Target;
end;

// StopProcessTree 在复制文件前停止旧版主程序和它的 Worker 进程树。
procedure StopProcessTree(ImageName: String);
var
  ResultCode: Integer;
begin
  Exec(ExpandConstant('{cmd}'), '/C taskkill /IM "' + ImageName + '" /T /F >NUL 2>NUL', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
end;

// StopGoodHRWorkerProcesses 只结束命令行指向当前安装目录的残留 Node Worker，避免锁住原生依赖导致升级回滚。
procedure StopGoodHRWorkerProcesses;
var
  ResultCode: Integer;
  Script: String;
  WorkerEntry: String;
begin
  WorkerEntry := ExpandConstant('{app}\worker\dist\main.js');
  Script := '$target = ''' + WorkerEntry + '''; ' +
    'Get-CimInstance Win32_Process -Filter "Name=''node.exe''" | ' +
    'Where-Object { $_.CommandLine -like (''*'' + $target + ''*'') } | ' +
    'ForEach-Object { Invoke-CimMethod -InputObject $_ -MethodName Terminate | Out-Null }';
  Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
    '-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -Command "' + Script + '"',
    '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
end;

// PrepareToInstall 对最终安装路径复查，空间不足或没有写入权限时不关闭现有程序。
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  FreeMB: Int64;
begin
  Result := CheckInstallDir(ExpandConstant('{app}'), FreeMB);
  if Result <> '' then Exit;
  StopProcessTree('goodhr-local-agent.exe');
  StopGoodHRWorkerProcesses;
  Sleep(500);
  Result := '';
end;
