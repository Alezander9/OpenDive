// Go functions the Swift shim calls (exported in speech_darwin.go).
void odAudio(short *samples, int n);
void odWords(const char *text);
void odChanged(void);
