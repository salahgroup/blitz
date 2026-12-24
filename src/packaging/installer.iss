#ifndef AppVersion
  #define AppVersion "1.1.0"
#endif

[Setup]
SourceDir=..\..
AppId={{B7A1F0C2-5E1D-4B7A-9C55-0B11722F1A01}
AppName=Blitz
AppVersion={#AppVersion}
DefaultDirName={autopf}\Blitz
PrivilegesRequired=lowest
OutputDir=dist
OutputBaseFilename=Blitz-Setup-{#AppVersion}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
SetupIconFile=src\packaging\blitz.ico
UninstallDisplayIcon={app}\Blitz.exe
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=yes

[Languages]
Name: "french"; MessagesFile: "compiler:Languages\French.isl"

[Tasks]
Name: "desktopicon"; Description: "Créer un raccourci sur le Bureau"

[InstallDelete]
Type: files; Name: "{app}\blitz-cli.exe"

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueName: "Blitz"; ValueType: none; Flags: deletevalue

[Files]
Source: "dist\Blitz.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "dist\blitz-linux-amd64"; DestDir: "{app}\server"; Flags: ignoreversion
Source: "dist\blitz-linux-arm64"; DestDir: "{app}\server"; Flags: ignoreversion
Source: "src\packaging\install.sh"; DestDir: "{app}\server"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Blitz"; Filename: "{app}\Blitz.exe"
Name: "{autodesktop}\Blitz"; Filename: "{app}\Blitz.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\Blitz.exe"; Description: "Ouvrir Blitz"; Flags: nowait postinstall skipifsilent
Filename: "{app}\Blitz.exe"; Flags: nowait; Check: Relaunch

[Code]
function Relaunch: Boolean;
begin
  Result := WizardSilent and (ExpandConstant('{param:RELAUNCH|0}') = '1');
end;
