; SWARM AI setup for Windows: installs for the current user (no administrator prompt), adds Start menu
; and desktop shortcuts and an entry in Settings > Apps, and opens SWARM AI at the end.
; makensis /DVERSION=1.2.3 /DSRC=<folder with swarm-app.exe swarm.exe swarm-ai.ico> /DOUT=<setup.exe> swarm-ai.nsi
Unicode true
!include "MUI2.nsh"

Name "SWARM AI"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\SWARM AI"
RequestExecutionLevel user
SetCompressor /SOLID lzma
BrandingText "SWARM AI ${VERSION}"

!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\SWARM AI"
!define MUI_ICON "${SRC}\swarm-ai.ico"
!define MUI_UNICON "${SRC}\swarm-ai.ico"
!define MUI_WELCOMEPAGE_TEXT "SWARM AI links your computers into one swarm, so heavy work runs on whichever of them are free.$\r$\n$\r$\nClick Install to set it up for your account. No administrator rights are needed."
!define MUI_FINISHPAGE_RUN "$INSTDIR\swarm-app.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open SWARM AI"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section
  nsExec::Exec 'taskkill /F /IM swarm-app.exe'
  SetOutPath "$INSTDIR"
  File "${SRC}\swarm-app.exe"
  File "${SRC}\swarm.exe"
  File "${SRC}\swarm-ai.ico"
  CreateShortcut "$SMPROGRAMS\SWARM AI.lnk" "$INSTDIR\swarm-app.exe" "" "$INSTDIR\swarm-ai.ico"
  CreateShortcut "$DESKTOP\SWARM AI.lnk" "$INSTDIR\swarm-app.exe" "" "$INSTDIR\swarm-ai.ico"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${UNINST}" "DisplayName" "SWARM AI"
  WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\swarm-ai.ico"
  WriteRegStr HKCU "${UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::Exec 'taskkill /F /IM swarm-app.exe'
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "SWARM AI"
  DeleteRegKey HKCU "${UNINST}"
  Delete "$SMPROGRAMS\SWARM AI.lnk"
  Delete "$DESKTOP\SWARM AI.lnk"
  RMDir /r "$INSTDIR"
SectionEnd
