Unicode True
Icon "assets\icon.ico"
UninstallIcon "assets\icon.ico"
RequestExecutionLevel user
Name "Skill Stats"
OutFile "Skill-Stats-Setup-0.9.0.exe"
InstallDir "$LOCALAPPDATA\Programs\Skill Stats"
!define REG "Software\Microsoft\Windows\CurrentVersion\Uninstall\hmck.skill-stats"
Section
 SetShellVarContext current
 SetOutPath "$INSTDIR"
 File "skill-stats.exe"
 WriteUninstaller "$INSTDIR\Uninstall.exe"
 CreateShortcut "$SMPROGRAMS\Skill Stats.lnk" "$INSTDIR\skill-stats.exe"
 WriteRegStr HKCU "${REG}" "DisplayName" "Skill Stats"
 WriteRegStr HKCU "${REG}" "DisplayVersion" "0.9.0"
 WriteRegStr HKCU "${REG}" "DisplayIcon" "$INSTDIR\skill-stats.exe"
 WriteRegStr HKCU "${REG}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
SectionEnd
Section "Uninstall"
 Delete "$SMPROGRAMS\Skill Stats.lnk"
 Delete "$INSTDIR\skill-stats.exe"
 Delete "$INSTDIR\skill-stats.exe.v*.bak"
 Delete "$INSTDIR\Uninstall.exe"
 RMDir "$INSTDIR"
 DeleteRegKey HKCU "${REG}"
SectionEnd
