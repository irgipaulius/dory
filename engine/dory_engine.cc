// Dory translation worker.
//
// One process loads every Opus-MT CTranslate2 model and speaks one JSON object
// per connection on a Unix socket. The Go client sends plain text. This process
// is the only place that tokenizes.
//
// Marian Opus-MT stops the decoder only when the source token list ends with
// the EOS token </s>. append_eos always adds that token after the SentencePiece
// pieces. max_decoding_length caps the decode at about 1.5 times the source
// piece count, plus 8.
//
// Compute type is FLOAT32. OpenBLAS has no INT8 GEMM on FreeBSD, and Ruy is
// not linked. INT8 model files are dequantized when the translator is built.

#include <ctranslate2/translator.h>
#include <sentencepiece_processor.h>

#include <dirent.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <unistd.h>

#include <algorithm>
#include <cctype>
#include <cerrno>
#include <csignal>
#include <cstdio>
#include <cstring>
#include <fstream>
#include <iostream>
#include <map>
#include <memory>
#include <sstream>
#include <stdexcept>
#include <string>
#include <vector>

namespace {

size_t max_decoding_length(size_t n_source_tokens) {
  if (n_source_tokens < 1) {
    n_source_tokens = 1;
  }
  return n_source_tokens + n_source_tokens / 2 + 8;
}

std::vector<std::string> append_eos(std::vector<std::string> pieces) {
  if (pieces.empty() || pieces.back() != "</s>") {
    pieces.push_back("</s>");
  }
  return pieces;
}

std::string trim_copy(std::string s) {
  size_t b = 0;
  while (b < s.size() && std::isspace(static_cast<unsigned char>(s[b]))) {
    ++b;
  }
  size_t e = s.size();
  while (e > b && std::isspace(static_cast<unsigned char>(s[e - 1]))) {
    --e;
  }
  return s.substr(b, e - b);
}

std::string json_escape(const std::string& s) {
  std::string out;
  out.reserve(s.size() + 8);
  for (unsigned char c : s) {
    switch (c) {
      case '"':
        out += "\\\"";
        break;
      case '\\':
        out += "\\\\";
        break;
      case '\n':
        out += "\\n";
        break;
      case '\r':
        out += "\\r";
        break;
      case '\t':
        out += "\\t";
        break;
      default:
        if (c < 0x20) {
          char buf[8];
          std::snprintf(buf, sizeof(buf), "\\u%04x", c);
          out += buf;
        } else {
          out.push_back(static_cast<char>(c));
        }
    }
  }
  return out;
}

struct Val {
  enum Kind { kNull, kBool, kString, kArray, kObject };
  Kind kind = kNull;
  bool b = false;
  std::string s;
  std::vector<Val> a;
  std::vector<std::pair<std::string, Val>> o;

  const Val* field(const std::string& key) const {
    for (const auto& kv : o) {
      if (kv.first == key) {
        return &kv.second;
      }
    }
    return nullptr;
  }

  std::string str() const { return kind == kString ? s : std::string(); }
};

class Parser {
 public:
  explicit Parser(const std::string& in) : in_(in) {}

  Val parse() {
    skip();
    return value();
  }

 private:
  const std::string& in_;
  size_t i_ = 0;

  void skip() {
    while (i_ < in_.size() && std::isspace(static_cast<unsigned char>(in_[i_]))) {
      ++i_;
    }
  }

  char peek() const { return i_ < in_.size() ? in_[i_] : '\0'; }

  char get() {
    if (i_ >= in_.size()) {
      throw std::runtime_error("truncated json");
    }
    return in_[i_++];
  }

  Val value() {
    skip();
    char c = peek();
    if (c == '"') {
      Val v;
      v.kind = Val::kString;
      v.s = parse_string();
      return v;
    }
    if (c == '{') {
      return parse_object();
    }
    if (c == '[') {
      return parse_array();
    }
    if (c == 't' || c == 'f') {
      return parse_bool();
    }
    if (c == 'n') {
      expect("null");
      return Val{};
    }
    if (c == '-' || std::isdigit(static_cast<unsigned char>(c))) {
      parse_number();
      return Val{};
    }
    throw std::runtime_error("bad json");
  }

  void expect(const char* lit) {
    for (const char* p = lit; *p; ++p) {
      if (get() != *p) {
        throw std::runtime_error("bad json literal");
      }
    }
  }

  Val parse_bool() {
    if (peek() == 't') {
      expect("true");
      Val v;
      v.kind = Val::kBool;
      v.b = true;
      return v;
    }
    expect("false");
    Val v;
    v.kind = Val::kBool;
    return v;
  }

  void parse_number() {
    if (peek() == '-') {
      get();
    }
    while (std::isdigit(static_cast<unsigned char>(peek()))) {
      get();
    }
    if (peek() == '.') {
      get();
      while (std::isdigit(static_cast<unsigned char>(peek()))) {
        get();
      }
    }
    if (peek() == 'e' || peek() == 'E') {
      get();
      if (peek() == '+' || peek() == '-') {
        get();
      }
      while (std::isdigit(static_cast<unsigned char>(peek()))) {
        get();
      }
    }
  }

  std::string parse_string() {
    if (get() != '"') {
      throw std::runtime_error("expected string");
    }
    std::string out;
    while (true) {
      if (i_ >= in_.size()) {
        throw std::runtime_error("unterminated string");
      }
      char c = get();
      if (c == '"') {
        return out;
      }
      if (c != '\\') {
        out.push_back(c);
        continue;
      }
      char e = get();
      switch (e) {
        case '"':
        case '\\':
        case '/':
          out.push_back(e);
          break;
        case 'b':
          out.push_back('\b');
          break;
        case 'f':
          out.push_back('\f');
          break;
        case 'n':
          out.push_back('\n');
          break;
        case 'r':
          out.push_back('\r');
          break;
        case 't':
          out.push_back('\t');
          break;
        case 'u': {
          unsigned cp = 0;
          for (int n = 0; n < 4; ++n) {
            char h = get();
            cp <<= 4;
            if (h >= '0' && h <= '9') {
              cp += static_cast<unsigned>(h - '0');
            } else if (h >= 'a' && h <= 'f') {
              cp += static_cast<unsigned>(h - 'a' + 10);
            } else if (h >= 'A' && h <= 'F') {
              cp += static_cast<unsigned>(h - 'A' + 10);
            } else {
              throw std::runtime_error("bad unicode escape");
            }
          }
          append_utf8(out, cp);
          break;
        }
        default:
          throw std::runtime_error("bad escape");
      }
    }
  }

  static void append_utf8(std::string& out, unsigned cp) {
    if (cp < 0x80) {
      out.push_back(static_cast<char>(cp));
    } else if (cp < 0x800) {
      out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
      out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
  }

  Val parse_array() {
    get();
    Val v;
    v.kind = Val::kArray;
    skip();
    if (peek() == ']') {
      get();
      return v;
    }
    while (true) {
      v.a.push_back(value());
      skip();
      char c = get();
      if (c == ']') {
        return v;
      }
      if (c != ',') {
        throw std::runtime_error("expected comma");
      }
    }
  }

  Val parse_object() {
    get();
    Val v;
    v.kind = Val::kObject;
    skip();
    if (peek() == '}') {
      get();
      return v;
    }
    while (true) {
      skip();
      std::string key = parse_string();
      skip();
      if (get() != ':') {
        throw std::runtime_error("expected colon");
      }
      v.o.emplace_back(key, value());
      skip();
      char c = get();
      if (c == '}') {
        return v;
      }
      if (c != ',') {
        throw std::runtime_error("expected comma");
      }
    }
  }
};

bool one_json(const std::string& buf) {
  size_t i = 0;
  while (i < buf.size() && std::isspace(static_cast<unsigned char>(buf[i]))) {
    ++i;
  }
  if (i >= buf.size() || (buf[i] != '{' && buf[i] != '[')) {
    return false;
  }
  int depth = 0;
  bool in_str = false;
  bool esc = false;
  for (; i < buf.size(); ++i) {
    char c = buf[i];
    if (in_str) {
      if (esc) {
        esc = false;
        continue;
      }
      if (c == '\\') {
        esc = true;
        continue;
      }
      if (c == '"') {
        in_str = false;
      }
      continue;
    }
    if (c == '"') {
      in_str = true;
      continue;
    }
    if (c == '{' || c == '[') {
      ++depth;
    } else if (c == '}' || c == ']') {
      --depth;
      if (depth == 0) {
        return true;
      }
    }
  }
  return false;
}

std::string read_file(const std::string& path) {
  std::ifstream in(path, std::ios::binary);
  if (!in) {
    throw std::runtime_error("cannot read " + path);
  }
  std::ostringstream ss;
  ss << in.rdbuf();
  return ss.str();
}

bool file_exists(const std::string& path) {
  std::ifstream in(path);
  return static_cast<bool>(in);
}

std::string join_path(const std::string& dir, const std::string& name) {
  if (dir.empty() || dir.back() == '/') {
    return dir + name;
  }
  return dir + "/" + name;
}

std::string first_file(const std::string& dir, const std::vector<std::string>& names) {
  for (const auto& name : names) {
    std::string path = join_path(dir, name);
    if (file_exists(path)) {
      return path;
    }
  }
  return "";
}

void ensure_vocab_txt(const std::string& dir) {
  std::string txt = join_path(dir, "shared_vocabulary.txt");
  if (file_exists(txt)) {
    return;
  }
  std::string json_path = join_path(dir, "shared_vocabulary.json");
  if (!file_exists(json_path)) {
    return;
  }
  Parser parser(read_file(json_path));
  Val root = parser.parse();
  if (root.kind != Val::kArray) {
    throw std::runtime_error("shared_vocabulary.json is not an array in " + dir);
  }
  std::ofstream out(txt, std::ios::binary);
  if (!out) {
    throw std::runtime_error("cannot write " + txt);
  }
  for (const auto& item : root.a) {
    if (item.kind != Val::kString || item.s.find('\n') != std::string::npos) {
      throw std::runtime_error("bad vocabulary token in " + dir);
    }
    out << item.s << '\n';
  }
}

struct Model {
  std::string version;
  sentencepiece::SentencePieceProcessor source;
  sentencepiece::SentencePieceProcessor target;
  std::unique_ptr<ctranslate2::Translator> translator;
};

std::string translate_one(Model& model, const std::string& text) {
  std::vector<std::string> pieces;
  auto status = model.source.Encode(text, &pieces);
  if (!status.ok()) {
    throw std::runtime_error(status.ToString());
  }
  size_t cap = max_decoding_length(pieces.size());
  pieces = append_eos(std::move(pieces));
  ctranslate2::TranslationOptions opt;
  opt.beam_size = 2;
  opt.max_decoding_length = cap;
  auto results = model.translator->translate_batch({pieces}, opt);
  if (results.empty() || results[0].hypotheses.empty()) {
    return "";
  }
  std::vector<std::string> hyp;
  for (const auto& tok : results[0].hypotheses[0]) {
    if (tok != "</s>" && tok != "<unk>") {
      hyp.push_back(tok);
    }
  }
  std::string out;
  status = model.target.Decode(hyp, &out);
  if (!status.ok()) {
    throw std::runtime_error(status.ToString());
  }
  return trim_copy(out);
}

class Service {
 public:
  Service(const std::string& models_dir, size_t threads) {
    ctranslate2::ReplicaPoolConfig pool;
    pool.num_threads_per_replica = threads;
    for (const auto& dir : list_dirs(models_dir)) {
      if (!file_exists(join_path(dir.second, "model.bin"))) {
        continue;
      }
      try {
        models_.emplace(dir.first, load_model(dir.second, pool));
      } catch (const std::exception& err) {
        std::cerr << "engine: skip " << dir.first << ": " << err.what() << std::endl;
      }
    }
  }

  std::string handle(const std::string& payload) {
    Parser parser(payload);
    Val msg = parser.parse();
    std::string op = "translate";
    if (const Val* v = msg.field("op")) {
      if (!v->str().empty()) {
        op = v->str();
      }
    }
    if (op == "ping") {
      std::ostringstream out;
      out << "{\"op\":\"pong\",\"models\":[";
      bool first = true;
      for (const auto& kv : models_) {
        if (!first) {
          out << ',';
        }
        first = false;
        out << '"' << json_escape(kv.first) << '"';
      }
      out << "]}\n";
      return out.str();
    }
    const Val* items = msg.field("items");
    if (items == nullptr || items->kind != Val::kArray) {
      return "{\"error\":\"missing items\"}\n";
    }
    std::ostringstream out;
    out << "{\"op\":\"translate\",\"items\":[";
    bool first = true;
    for (const auto& item : items->a) {
      std::string text = item.field("text") ? item.field("text")->str() : "";
      std::string source = item.field("source") ? item.field("source")->str() : "";
      std::string target = item.field("target") ? item.field("target")->str() : "";
      auto found = models_.find(source + "-" + target);
      if (found == models_.end()) {
        return "{\"error\":\"no model for " + json_escape(source + "-" + target) + "\"}\n";
      }
      std::string translated = translate_one(*found->second, text);
      if (!first) {
        out << ',';
      }
      first = false;
      out << "{\"text\":\"" << json_escape(translated) << "\",\"model_version\":\""
          << json_escape(found->second->version) << "\"}";
    }
    out << "]}\n";
    return out.str();
  }

 private:
  std::map<std::string, std::unique_ptr<Model>> models_;

  static std::vector<std::pair<std::string, std::string>> list_dirs(const std::string& root) {
    std::vector<std::pair<std::string, std::string>> out;
    DIR* dir = opendir(root.c_str());
    if (dir == nullptr) {
      return out;
    }
    while (dirent* ent = readdir(dir)) {
      std::string name = ent->d_name;
      if (name == "." || name == "..") {
        continue;
      }
      std::string path = join_path(root, name);
      struct stat st {};
      if (stat(path.c_str(), &st) != 0 || !S_ISDIR(st.st_mode)) {
        continue;
      }
      out.emplace_back(name, path);
    }
    closedir(dir);
    std::sort(out.begin(), out.end());
    return out;
  }

  static std::unique_ptr<Model> load_model(const std::string& dir,
                                           const ctranslate2::ReplicaPoolConfig& pool) {
    ensure_vocab_txt(dir);
    std::string src_path = first_file(dir, {"source.spm", "sentencepiece.model", "bpe.model"});
    if (src_path.empty()) {
      throw std::runtime_error("no sentencepiece model");
    }
    std::string tgt_path = first_file(dir, {"target.spm"});
    if (tgt_path.empty()) {
      tgt_path = src_path;
    }
    auto model = std::make_unique<Model>();
    std::string version_path = join_path(dir, "VERSION");
    if (file_exists(version_path)) {
      model->version = trim_copy(read_file(version_path));
    }
    if (model->version.empty()) {
      model->version = "float32";
    }
    auto status = model->source.Load(src_path);
    if (!status.ok()) {
      throw std::runtime_error(status.ToString());
    }
    status = model->target.Load(tgt_path);
    if (!status.ok()) {
      throw std::runtime_error(status.ToString());
    }
    model->translator = std::make_unique<ctranslate2::Translator>(
        dir, ctranslate2::Device::CPU, ctranslate2::ComputeType::FLOAT32,
        std::vector<int>{0}, false, pool);
    return model;
  }
};

int serve(const std::string& socket_path, Service& service) {
  int fd = socket(AF_UNIX, SOCK_STREAM, 0);
  if (fd < 0) {
    std::perror("socket");
    return 1;
  }
  sockaddr_un addr{};
  addr.sun_family = AF_UNIX;
  if (socket_path.size() >= sizeof(addr.sun_path)) {
    std::cerr << "engine: socket path is too long" << std::endl;
    return 1;
  }
  std::strncpy(addr.sun_path, socket_path.c_str(), sizeof(addr.sun_path) - 1);
  unlink(socket_path.c_str());
  if (bind(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0) {
    std::perror("bind");
    return 1;
  }
  chmod(socket_path.c_str(), 0600);
  if (listen(fd, 16) != 0) {
    std::perror("listen");
    return 1;
  }
  while (true) {
    int client = accept(fd, nullptr, nullptr);
    if (client < 0) {
      if (errno == EINTR) {
        continue;
      }
      std::perror("accept");
      break;
    }
    std::string buf;
    char tmp[4096];
    while (!one_json(buf)) {
      ssize_t n = read(client, tmp, sizeof(tmp));
      if (n <= 0) {
        break;
      }
      buf.append(tmp, static_cast<size_t>(n));
      if (buf.size() > 8 * 1024 * 1024) {
        break;
      }
    }
    std::string reply;
    try {
      if (!one_json(buf)) {
        reply = "{\"error\":\"bad request\"}\n";
      } else {
        reply = service.handle(buf);
      }
    } catch (const std::exception& err) {
      reply = "{\"error\":\"" + json_escape(err.what()) + "\"}\n";
    }
    (void)write(client, reply.data(), reply.size());
    close(client);
  }
  close(fd);
  unlink(socket_path.c_str());
  return 0;
}

}  // namespace

int main(int argc, char** argv) {
  std::string socket_path;
  std::string models;
  int threads = 1;
  for (int i = 1; i < argc; ++i) {
    std::string arg = argv[i];
    auto need = [&](const char* name) -> std::string {
      if (i + 1 >= argc) {
        throw std::runtime_error(std::string("missing value for ") + name);
      }
      return argv[++i];
    };
    try {
      if (arg == "--socket") {
        socket_path = need("--socket");
      } else if (arg == "--models") {
        models = need("--models");
      } else if (arg == "--threads") {
        threads = std::stoi(need("--threads"));
      } else if (arg == "--help" || arg == "-h") {
        std::cout << "usage: dory-engine --socket PATH --models DIR [--threads N]\n";
        return 0;
      } else {
        std::cerr << "unknown argument " << arg << std::endl;
        return 2;
      }
    } catch (const std::exception& err) {
      std::cerr << err.what() << std::endl;
      return 2;
    }
  }
  if (socket_path.empty() || models.empty()) {
    std::cerr << "usage: dory-engine --socket PATH --models DIR [--threads N]\n";
    return 2;
  }
  if (threads < 1) {
    threads = 1;
  }
  std::string thr = std::to_string(threads);
  setenv("OMP_NUM_THREADS", thr.c_str(), 1);
  setenv("OPENBLAS_NUM_THREADS", thr.c_str(), 1);
  setenv("GOTO_NUM_THREADS", thr.c_str(), 1);
  std::signal(SIGPIPE, SIG_IGN);
  try {
    Service service(models, static_cast<size_t>(threads));
    return serve(socket_path, service);
  } catch (const std::exception& err) {
    std::cerr << "engine: " << err.what() << std::endl;
    return 1;
  }
}
