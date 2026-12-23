package mongosession

// UpdateView lets a test refuse the one command that updates the view.
var UpdateView = (*Store).updateView
