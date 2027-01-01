; Hooks for the Windows installer that mygo builds (mygo.json: windows.installerInclude).

; "Use as mail app" registers MailCove for email links (internal/nativeui/mail_handler_windows.go).
; Take that back, or Windows would go on offering an app that is gone.
!macro customUnInstall
  DeleteRegValue HKCU "Software\RegisteredApplications" "MailCove"
  DeleteRegKey HKCU "Software\MailCove\Capabilities"
  DeleteRegKey /ifempty HKCU "Software\MailCove"
  DeleteRegKey HKCU "Software\Classes\MailCove.Url.mailto"
!macroend
