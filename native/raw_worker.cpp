#include <libraw/libraw.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <unistd.h>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <sstream>
#include <string>

static std::string quoted(const char *text) {
    std::ostringstream out;
    out << '"';
    for (const unsigned char *p = reinterpret_cast<const unsigned char *>(text); *p; ++p) {
        if (*p == '"' || *p == '\\') out << '\\' << *p;
        else if (*p < 32) {
            char escaped[7];
            std::snprintf(escaped, sizeof escaped, "\\u%04x", *p);
            out << escaped;
        } else out << *p;
    }
    out << '"';
    return out.str();
}

static int failure(const char *code, const std::string &message) {
    std::printf("{\"protocol\":1,\"error\":%s,\"code\":%s}\n",
                quoted(message.c_str()).c_str(), quoted(code).c_str());
    return 0;
}

static unsigned long number(const char *arg) {
    char *end = nullptr;
    unsigned long value = std::strtoul(arg, &end, 10);
    return end && *end == 0 ? value : 0;
}

static void data_error(void *count, const char *, const INT64) {
    ++*static_cast<int *>(count);
}

int main(int argc, char **argv) {
    if (argc == 2 && std::strcmp(argv[1], "version") == 0) {
        std::printf("{\"protocol\":1,\"libraw\":%s}\n", quoted(libraw_version()).c_str());
        return 0;
    }
    if (argc != 5 || std::strcmp(argv[1], "v1") != 0)
        return failure("protocol", "expected v1 identify|thumb|decode max-pixels raw-memory-MiB, input on fd 3");
    const std::string operation(argv[2]);
    const unsigned long max_pixels = number(argv[3]), memory_mb = number(argv[4]);
    if ((operation != "identify" && operation != "thumb" && operation != "decode") ||
        max_pixels == 0 || max_pixels > 80000000 || memory_mb < 32 || memory_mb > 512)
        return failure("protocol", "invalid operation or resource limits");
    struct rlimit core = {0, 0}, cpu = {30, 31};
    if (setrlimit(RLIMIT_CORE, &core) || setrlimit(RLIMIT_CPU, &cpu))
        return failure("limits", "could not establish worker resource limits");
    struct stat input;
    if (fstat(3, &input) || !S_ISREG(input.st_mode) || input.st_size <= 0 ||
        input.st_size > 512LL * 1024 * 1024)
        return failure("input", "input must be a non-empty regular file no larger than 512 MiB");
    std::unique_ptr<libraw_data_t, decltype(&libraw_close)> raw(libraw_init(0), libraw_close);
    if (!raw) return failure("memory", "LibRaw initialization failed");
    raw->rawparams.max_raw_memory_mb = static_cast<unsigned>(memory_mb);
    int data_errors = 0;
    libraw_set_dataerror_handler(raw.get(), data_error, &data_errors);
    int rc = libraw_open_file(raw.get(), "/dev/fd/3");
    if (rc) return failure("unsupported_format", std::string("LibRaw identify: ") + libraw_strerror(rc));
    const libraw_image_sizes_t sizes = raw->sizes;
    const unsigned bits = raw->color.raw_bps;
    if (sizes.width == 0 || sizes.height == 0 ||
        static_cast<unsigned long long>(sizes.width) * sizes.height > max_pixels ||
        static_cast<unsigned long long>(sizes.raw_width) * sizes.raw_height > max_pixels ||
        sizes.width > 32768 || sizes.height > 32768)
        return failure("pixel_limit", "sensor or active-area dimensions exceed configured pixel limits");
    libraw_processed_image_t *image = nullptr;
    if (operation == "thumb") {
        rc = libraw_unpack_thumb(raw.get());
        if (rc == LIBRAW_NO_THUMBNAIL || rc == LIBRAW_UNSUPPORTED_THUMBNAIL)
            return failure("no_thumbnail", std::string("LibRaw embedded preview: ") + libraw_strerror(rc));
        if (!rc) image = libraw_dcraw_make_mem_thumb(raw.get(), &rc);
    } else if (operation == "decode") {
        raw->params.user_flip = 0;
        raw->params.half_size = 0;
        raw->params.use_camera_wb = 1;
        libraw_set_demosaic(raw.get(), 0);
        libraw_set_output_bps(raw.get(), 8);
        libraw_set_output_color(raw.get(), 1);
        libraw_set_gamma(raw.get(), 0, 1.0 / 2.4);
        libraw_set_gamma(raw.get(), 1, 12.92);
        libraw_set_no_auto_bright(raw.get(), 1);
        rc = libraw_unpack(raw.get());
        if (!rc) rc = libraw_dcraw_process(raw.get());
        if (!rc) image = libraw_dcraw_make_mem_image(raw.get(), &rc);
    }
    std::unique_ptr<libraw_processed_image_t, decltype(&libraw_dcraw_clear_mem)> owned(image, libraw_dcraw_clear_mem);
    if (rc || data_errors)
        return failure("decode_failed", std::string("LibRaw ") + operation + ": " +
                       (rc ? libraw_strerror(rc) : "damaged/truncated image data"));
    const char *kind = "none";
    unsigned width = 0, height = 0, length = 0;
    if (image) {
        width = image->width; height = image->height; length = image->data_size;
        if (image->type == LIBRAW_IMAGE_JPEG) kind = "jpeg";
        else if (image->type == LIBRAW_IMAGE_BITMAP && image->bits == 8 && image->colors == 3)
            kind = "rgb8";
        else return failure("unsupported_preview", "LibRaw returned an unsupported pixel layout");
        if (length == 0 || length > 256U * 1024 * 1024 ||
            static_cast<unsigned long long>(width) * height > max_pixels)
            return failure("pixel_limit", "LibRaw preview exceeds output limits");
    }
    std::ostringstream header;
    header << "{\"protocol\":1,\"libraw\":" << quoted(libraw_version())
           << ",\"make\":" << quoted(raw->idata.make) << ",\"model\":" << quoted(raw->idata.model)
           << ",\"rawWidth\":" << sizes.raw_width << ",\"rawHeight\":" << sizes.raw_height
           << ",\"activeLeft\":" << sizes.left_margin << ",\"activeTop\":" << sizes.top_margin
           << ",\"activeWidth\":" << sizes.width << ",\"activeHeight\":" << sizes.height
           << ",\"bits\":" << bits << ",\"flip\":" << sizes.flip
           << ",\"width\":" << width << ",\"height\":" << height
           << ",\"warnings\":" << raw->process_warnings
           << ",\"kind\":" << quoted(kind) << ",\"length\":" << length << "}\n";
    const std::string text = header.str();
    if (std::fwrite(text.data(), 1, text.size(), stdout) != text.size() ||
        (length && std::fwrite(image->data, 1, length, stdout) != length)) {
        std::fprintf(stderr, "worker output was interrupted\n");
        return 2;
    }
    return 0;
}
