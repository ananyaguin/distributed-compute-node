; dcn setup for Windows: installs for the current user (no administrator prompt), adds Start menu
; and desktop shortcuts and an entry in Settings > Apps, and opens dcn at the end.
; makensis /DVERSION=1.2.3 /DSRC=<folder with dcn-app.exe dcn.exe dcn.ico> /DOUT=<setup.exe> dcn.nsi
Unicode true
!include "MUI2.nsh"

Name "dcn"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\dcn"
RequestExecutionLevel user
SetCompressor /SOLID lzma
BrandingText "dcn ${VERSION}"

!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\dcn"
!define MUI_ICON "${SRC}\dcn.ico"
!define MUI_UNICON "${SRC}\dcn.ico"
!define MUI_WELCOMEPAGE_TEXT "dcn links your computers into one group, so heavy work runs on whichever of them are free.$\r$\n$\r$\nClick Install to set it up for your account. No administrator rights are needed."
!define MUI_FINISHPAGE_RUN "$INSTDIR\dcn-app.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open dcn"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section
  nsExec::Exec 'taskkill /F /IM dcn-app.exe'
  SetOutPath "$INSTDIR"
  File "${SRC}\dcn-app.exe"
  File "${SRC}\dcn.exe"
  File "${SRC}\dcn.ico"
  CreateShortcut "$SMPROGRAMS\dcn.lnk" "$INSTDIR\dcn-app.exe" "" "$INSTDIR\dcn.ico"
  CreateShortcut "$DESKTOP\dcn.lnk" "$INSTDIR\dcn-app.exe" "" "$INSTDIR\dcn.ico"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${UNINST}" "DisplayName" "dcn"
  WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\dcn.ico"
  WriteRegStr HKCU "${UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::Exec 'taskkill /F /IM dcn-app.exe'
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "dcn"
  DeleteRegKey HKCU "${UNINST}"
  Delete "$SMPROGRAMS\dcn.lnk"
  Delete "$DESKTOP\dcn.lnk"
  RMDir /r "$INSTDIR"
SectionEnd
