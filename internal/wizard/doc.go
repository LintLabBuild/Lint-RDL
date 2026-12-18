// Package wizard is the Windows setup window: a normal installer with a
// logo, a welcome page, a choice of install folder and download folder,
// options, a progress page and a finish page. It draws with plain Win32
// calls (no extra libraries) and does not install anything itself: the
// caller passes a function that does.
package wizard
