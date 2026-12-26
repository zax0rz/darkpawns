Unicode true
Name "Dark Pawns Observer"
OutFile "DarkPawnsObserverInstall.exe"
Icon "pawn.ico"
UninstallIcon "pawn.ico"
InstallDir "$LOCALAPPDATA\Programs\Dark Pawns Observer"
RequestExecutionLevel user
SetCompressor /SOLID lzma
Page instfiles
UninstPage uninstConfirm
UninstPage instfiles
Section
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File "Dark Pawns Observer.exe"
  File "NOTICES.txt"
  File "START.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Dark Pawns Observer.lnk" "$INSTDIR\Dark Pawns Observer.exe"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DarkPawnsObserver" "DisplayName" "Dark Pawns Observer"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DarkPawnsObserver" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DarkPawnsObserver" "DisplayIcon" "$INSTDIR\Dark Pawns Observer.exe"
SectionEnd
Section "Uninstall"
  SetShellVarContext current
  Delete "$SMPROGRAMS\Dark Pawns Observer.lnk"
  Delete "$INSTDIR\Dark Pawns Observer.exe"
  Delete "$INSTDIR\NOTICES.txt"
  Delete "$INSTDIR\START.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DarkPawnsObserver"
SectionEnd
