/* SPDX-License-Identifier: GPL-3.0-or-later */
#include <stdio.h>
#include "tinyasr.h"

static void emit_ready(tinyasr_file *file) {
    const char *segments;
    while ((segments = tinyasr_file_next(file)) != NULL) {
        puts(segments);
    }
}

/* stdin: mono 16 kHz f32le; stdout: one JSON segment array per line. */
int main(int argc, char **argv) {
    if (argc != 4) {
        fputs("usage: tinyasr-transcribe MODEL VAD LANGUAGE\n", stderr);
        return 2;
    }
    char error[512] = {0};
    tinyasr_models *model = tinyasr_load_file(argv[1], argv[2], error, sizeof error);
    if (model == NULL) {
        fprintf(stderr, "model load: %s\n", error);
        return 1;
    }
    tinyasr_set_threads(model, 4);
    tinyasr_file *file = tinyasr_file_new(model, argv[3], 4, error, sizeof error);
    if (file == NULL) {
        fprintf(stderr, "transcription setup: %s\n", error);
        tinyasr_free(model);
        return 1;
    }
    float pcm[16000];
    size_t count;
    int failure = 0;
    while ((count = fread(pcm, 1, sizeof pcm, stdin)) != 0) {
        if (count % sizeof pcm[0] != 0) {
            fputs("incomplete PCM sample\n", stderr);
            failure = 1;
            break;
        }
        tinyasr_file_push(file, pcm, count / sizeof pcm[0]);
        emit_ready(file);
    }
    failure |= ferror(stdin);
    if (!failure) {
        tinyasr_file_finish(file);
        emit_ready(file);
    }
    tinyasr_file_free(file);
    tinyasr_free(model);
    return failure || fflush(stdout) == EOF || ferror(stdout);
}
