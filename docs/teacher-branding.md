# Teacher branding

The Android app ships with generic Vidi artwork. Once a device is enrolled it
shows its teacher's branding instead; an unenrolled device always shows Vidi.

| Branding | Set by | Where it shows |
| --- | --- | --- |
| Home screen image | Teacher, Account settings → App branding | The status screen image |
| Default lock image | Teacher | A locked Android device whose lock has no image of its own |
| App block image | Teacher | The overlay that covers a blocked app |
| App icon | Developer, while impersonating the teacher | The launcher icon |

Images are uploaded to the server and reach devices on their next check-in.
Missing, reset or non-HTTPS images keep the bundled artwork. iPhones and iPads
show none of this branding.

## App icons

Android cannot take a launcher icon from the server, so every teacher icon is
bundled in the app as an `activity-alias` of `MainActivity`. The server only
stores the icon's key. After a check-in, the app enables the alias for that key
and disables the others. Unknown keys, an unset key and unenrollment all show
the Vidi icon (`.LauncherDefault`).

Switching icons can remove the app's shortcut from a student's home screen on
some launchers; the app stays in the app drawer. The app only switches when the
key actually changes.

### Adding a teacher's icon

The bundled `school` alias uses generic artwork. To customize a private build,
replace `android/app/src/main/res/drawable-nodpi/launcher_school.jpg` during
packaging and set the teacher’s launcher key to `school`. Before upgrading a
device with a retired alias, reset its icon to the default on the previous
version so the launcher entry stays visible.

Pick a key of lowercase letters, digits and underscores, for example
`ada_lovelace`, then add:

1. The artwork: `app/src/main/res/drawable-nodpi/launcher_<key>.png` (or
   `.jpg`), a square image of at most 500 KiB.
2. `app/src/main/res/drawable/ic_launcher_<key>.xml`: the foreground, insetting
   the artwork so it fits the launcher mask.
3. `app/src/main/res/mipmap-anydpi-v26/ic_launcher_<key>.xml`: the adaptive
   icon, with a background colour in `values/colors.xml`.
4. An `activity-alias` in `AndroidManifest.xml`, copied from
   `.LauncherSchool`, with `android:enabled="false"` and the new icon.
5. The key and alias in `LauncherIcons.teacherAliases`.

`LauncherIconsTest` fails until the manifest and `LauncherIcons` agree. After
the release that bundles the icon, a developer impersonates the teacher and
enters the key under Account settings → App branding → App icon. Devices still
on an older release keep the Vidi icon until they update.
