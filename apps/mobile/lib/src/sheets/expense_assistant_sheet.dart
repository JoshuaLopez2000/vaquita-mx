part of '../sheets.dart';

class _ExpenseAssistantSheet extends StatefulWidget {
  const _ExpenseAssistantSheet({
    required this.group,
    this.pickReceiptImage,
  });

  final ExpenseGroup group;
  final ReceiptPickerCallback? pickReceiptImage;

  @override
  State<_ExpenseAssistantSheet> createState() => _ExpenseAssistantSheetState();
}

class _ExpenseAssistantSheetState extends State<_ExpenseAssistantSheet> {
  static const _maxReceiptBytes = 4 * 1024 * 1024; // 4 MiB

  final _textController = TextEditingController();
  PickedReceiptImage? _receipt;
  bool _analyzing = false;
  String? _errorMessage;

  @override
  void dispose() {
    _textController.dispose();
    super.dispose();
  }

  Future<PickedReceiptImage?> _defaultPickImage(
    ReceiptImageSource source,
  ) async {
    final picker = ImagePicker();
    final picked = await picker.pickImage(
      source: source == ReceiptImageSource.camera
          ? ImageSource.camera
          : ImageSource.gallery,
      maxWidth: 1600,
      maxHeight: 1600,
      imageQuality: 84,
    );
    if (picked == null) return null;
    final bytes = await picked.readAsBytes();
    final declared = picked.mimeType?.trim().toLowerCase() ?? '';
    final mime = switch (declared) {
      'image/png' => 'image/png',
      'image/webp' => 'image/webp',
      'image/jpeg' || 'image/jpg' => 'image/jpeg',
      _ => _inferMimeFromName(picked.name),
    };
    return PickedReceiptImage(
      bytes: bytes,
      mimeType: mime,
      name: picked.name.isNotEmpty ? picked.name : 'ticket.jpg',
    );
  }

  static String _inferMimeFromName(String name) {
    final lower = name.toLowerCase();
    if (lower.endsWith('.png')) return 'image/png';
    if (lower.endsWith('.webp')) return 'image/webp';
    return 'image/jpeg';
  }

  Future<void> _selectImage(ReceiptImageSource source) async {
    final l10n = AppLocalizations.of(context)!;
    try {
      final picker = widget.pickReceiptImage ?? _defaultPickImage;
      final selected = await picker(source);
      if (selected == null || !mounted) return;
      if (selected.bytes.length > _maxReceiptBytes) {
        setState(() {
          _errorMessage = l10n.aiImageTooLargeError;
        });
        return;
      }
      setState(() {
        _receipt = selected;
        _errorMessage = null;
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _errorMessage = l10n.requestFailed;
      });
    }
  }

  Future<void> _analyze() async {
    final l10n = AppLocalizations.of(context)!;
    final text = _textController.text.trim();
    final receipt = _receipt;
    if (text.isEmpty && receipt == null) {
      setState(() {
        _errorMessage = l10n.aiEmptyInputError;
      });
      return;
    }

    setState(() {
      _analyzing = true;
      _errorMessage = null;
    });

    try {
      final draft = await context.read<AppCubit>().parseExpenseWithAssistant(
            groupId: widget.group.id,
            text: text,
            imageBytes: receipt?.bytes,
            imageMimeType: receipt?.mimeType,
          );
      if (!mounted) return;
      Navigator.pop(context, draft);
    } on ApiException catch (error) {
      if (!mounted) return;
      setState(() {
        _analyzing = false;
        _errorMessage = switch (error.code) {
          'authentication_required' => l10n.aiRequiresSignIn,
          'server_unavailable' => l10n.aiRequiresInternet,
          _ => localizedError(l10n, error.code, fallback: l10n.aiUnavailableError),
        };
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _analyzing = false;
        _errorMessage = l10n.aiUnavailableError;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final l10n = AppLocalizations.of(context)!;
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    final receipt = _receipt;

    return SingleChildScrollView(
      padding: EdgeInsets.fromLTRB(
        24,
        16,
        24,
        24 + MediaQuery.viewInsetsOf(context).bottom,
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const _SheetHandle(),
          Row(
            children: [
              Icon(Icons.auto_awesome_rounded, color: colors.primary),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  l10n.aiAssistantTitle,
                  style: theme.textTheme.headlineSmall,
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            l10n.aiAssistantSubtitle,
            style: theme.textTheme.bodyMedium?.copyWith(
              color: colors.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 16),
          TextField(
            key: const Key('assistant-text-field'),
            controller: _textController,
            enabled: !_analyzing,
            autofocus: true,
            minLines: 2,
            maxLines: 4,
            maxLength: 1000,
            textCapitalization: TextCapitalization.sentences,
            decoration: InputDecoration(
              labelText: l10n.aiAssistantInputLabel,
              hintText: l10n.aiAssistantInputHint,
              alignLabelWithHint: true,
              prefixIcon: const Padding(
                padding: EdgeInsets.only(bottom: 24),
                child: Icon(Icons.notes_rounded),
              ),
            ),
            onChanged: (_) {
              if (_errorMessage != null) {
                setState(() => _errorMessage = null);
              }
            },
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 10,
            runSpacing: 8,
            children: [
              OutlinedButton.icon(
                key: const Key('assistant-pick-gallery'),
                onPressed: _analyzing
                    ? null
                    : () => _selectImage(ReceiptImageSource.gallery),
                icon: const Icon(Icons.photo_library_outlined, size: 18),
                label: Text(l10n.aiAttachGallery),
              ),
              if (!kIsWeb)
                OutlinedButton.icon(
                  key: const Key('assistant-pick-camera'),
                  onPressed: _analyzing
                      ? null
                      : () => _selectImage(ReceiptImageSource.camera),
                  icon: const Icon(Icons.photo_camera_outlined, size: 18),
                  label: Text(l10n.aiAttachCamera),
                ),
            ],
          ),
          if (receipt != null) ...[
            const SizedBox(height: 12),
            Container(
              key: const Key('assistant-attached-receipt'),
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              decoration: BoxDecoration(
                color: colors.secondaryContainer.withValues(alpha: 0.65),
                borderRadius: BorderRadius.circular(14),
              ),
              child: Row(
                children: [
                  const Icon(Icons.receipt_outlined, size: 20),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      receipt.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.labelLarge,
                    ),
                  ),
                  IconButton(
                    key: const Key('assistant-remove-image'),
                    tooltip: l10n.aiRemoveReceipt,
                    visualDensity: VisualDensity.compact,
                    onPressed: _analyzing
                        ? null
                        : () => setState(() => _receipt = null),
                    icon: const Icon(Icons.close_rounded, size: 18),
                  ),
                ],
              ),
            ),
          ],
          if (_errorMessage != null) ...[
            const SizedBox(height: 12),
            Container(
              key: const Key('assistant-error-banner'),
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: colors.errorContainer,
                borderRadius: BorderRadius.circular(14),
              ),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Icon(
                    Icons.error_outline_rounded,
                    size: 20,
                    color: colors.onErrorContainer,
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      _errorMessage!,
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: colors.onErrorContainer,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ],
          const SizedBox(height: 18),
          FilledButton.icon(
            key: const Key('assistant-analyze-button'),
            onPressed: _analyzing ? null : _analyze,
            icon: _analyzing
                ? const SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(strokeWidth: 2.2),
                  )
                : const Icon(Icons.auto_awesome_rounded),
            label: Text(
              _analyzing ? l10n.aiAnalyzingButton : l10n.aiAnalyzeButton,
            ),
          ),
        ],
      ),
    );
  }
}
