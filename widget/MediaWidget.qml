// Events view widget: Sailfish's own media card (as on the lock screen),
// so App Support players such as YT Music can be controlled when unlocked.
import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Media 1.0

Item {
    id: root

    width: parent ? parent.width : 0
    implicitHeight: shown ? mpris.item.height + 2 * Theme.paddingSmall : 0
    height: implicitHeight
    visible: shown

    readonly property bool shown: mpris.item !== null && mpris.item.enabled

    MprisPlayerControls {
        id: mpris

        y: Theme.paddingSmall

        onItemChanged: {
            if (item) {
                item.width = Qt.binding(function() { return root.width })
                item.buttonSize = Theme.iconSizeLarge
                item.textColor = Qt.binding(function() { return Theme.primaryColor })
            }
        }

        // Hide 30 minutes after playback stops, like the lock screen does.
        Timer {
            id: expiry

            readonly property bool playing: mpris.item && mpris.item.isPlaying

            interval: 30 * 60 * 1000
            onPlayingChanged: {
                if (playing) {
                    stop()
                    mpris.item.enabled = true
                } else {
                    restart()
                }
            }
            onTriggered: if (mpris.item) mpris.item.enabled = false
        }
    }
}
