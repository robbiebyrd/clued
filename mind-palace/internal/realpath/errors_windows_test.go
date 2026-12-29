package realpath

import "syscall"

const tooLong, notAFolder, circle = errorFilenameExceedsRange, errorDirectory, errorCantResolveFilename

var passing = []syscall.Errno{errorBadNetPath, 59, 121} // an unexpected network error, a timeout
