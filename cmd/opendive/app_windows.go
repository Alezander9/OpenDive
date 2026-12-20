package main

// trayMenu is where the startup line sends the user to quit.
const trayMenu = "the OD icon's menu in the notification area"

// relaunch is a macOS need (permissions belong to the app); Windows runs the binary as it is.
func relaunch() bool { return false }
