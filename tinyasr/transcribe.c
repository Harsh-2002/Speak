/* SPDX-License-Identifier: GPL-3.0-or-later */
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include "tinyasr.h"

static void emit_ready(tinyasr_file *file) {
    const char *segments;
    while ((segments = tinyasr_file_next(file)) != NULL) {
        puts(segments);
    }
}

/* Live input is mono PCM16 at 16 kHz; emit one array of upstream events per line. */
static int transcribe_live(tinyasr_models *model, const char *language, char *error, size_t error_len) {
    tinyasr_session *session = tinyasr_session_new(model, language, NULL, 4, 0, error, error_len);
    if (session == NULL) {
        fprintf(stderr, "live session setup: %s\n", error);
        return 1;
    }
    uint8_t bytes[3200];
    float samples[1600];
    size_t count;
    int failure = 0;
    while ((count = fread(bytes, 1, sizeof bytes, stdin)) != 0) {
        if (count % 2 != 0) {
            failure = 1;
            break;
        }
        for (size_t i = 0; i < count / 2; i++) {
            uint16_t value = bytes[2 * i] | ((uint16_t)bytes[2 * i + 1] << 8);
            int32_t signed_value = value <= INT16_MAX ? value : (int32_t)value - 65536;
            samples[i] = signed_value / 32768.0f;
        }
        const char *events = tinyasr_session_push(session, samples, count / 2);
        if (events != NULL && (puts(events) == EOF || fflush(stdout) == EOF)) {
            failure = 1;
            break;
        }
    }
    failure |= ferror(stdin);
    if (!failure) {
        const char *events = tinyasr_session_finish(session);
        if (events != NULL) {
            failure = puts(events) == EOF || fflush(stdout) == EOF;
        }
    }
    tinyasr_session_free(session);
    return failure != 0;
}

/* Batch input is mono 16 kHz f32le; stdout is one JSON segment array per line. */
int main(int argc, char **argv) {
    int live = argc == 5 && strcmp(argv[4], "--live") == 0;
    if (argc != 4 && !live) {
        fputs("usage: tinyasr-transcribe MODEL VAD LANGUAGE [--live]\n", stderr);
        return 2;
    }
    char error[512] = {0};
    tinyasr_models *model = tinyasr_load_file(argv[1], argv[2], error, sizeof error);
    if (model == NULL) {
        fprintf(stderr, "model load: %s\n", error);
        return 1;
    }
    tinyasr_set_threads(model, live ? 2 : 4);
    if (live) {
        int status = transcribe_live(model, argv[3], error, sizeof error);
        tinyasr_free(model);
        return status;
    }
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
